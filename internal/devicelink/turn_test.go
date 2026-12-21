package devicelink

import (
	"bytes"
	"context"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/platteXDlol/alfred-server/internal/audio"
	"github.com/platteXDlol/alfred-server/internal/turn"
	"github.com/platteXDlol/alfred-server/internal/wyoming"
)

func noModels(context.Context, string) (turn.Models, error) {
	return nil, &turn.NotConfiguredError{Job: "full model"}
}

// fakeModels hears what the device sent, answers one sentence and speaks it.
type fakeModels struct {
	mu        sync.Mutex
	heard     []byte
	format    audio.Format
	slowSpeak bool // Speak streams until the turn is cancelled (for barge-in)
	cancelled chan struct{}
}

func (m *fakeModels) Transcribe(_ context.Context, pcm []byte, f audio.Format) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.heard, m.format = pcm, f
	return "Turn on the lights", nil
}

func (m *fakeModels) Answer(_ context.Context, _ string, onDelta func(string) error) (turn.Path, error) {
	return turn.PathFullModel, onDelta("Of course, sir.")
}

func (m *fakeModels) Speak(ctx context.Context, _ string) (audio.Format, io.ReadCloser, error) {
	f := audio.Format{Rate: 22050, Width: 2, Channels: 1}
	if !m.slowSpeak {
		return f, io.NopCloser(bytes.NewReader(make([]byte, 4410))), nil // 100 ms
	}
	return f, &blockingAudio{ctx: ctx, done: m.cancelled}, nil
}

// blockingAudio yields one chunk, then blocks until the turn's context ends.
type blockingAudio struct {
	ctx  context.Context
	sent bool
	done chan struct{}
}

func (b *blockingAudio) Read(p []byte) (int, error) {
	if !b.sent {
		b.sent = true
		return copy(p, make([]byte, 4410)), nil
	}
	<-b.ctx.Done()
	close(b.done)
	return 0, b.ctx.Err()
}
func (b *blockingAudio) Close() error { return nil }

func withModels(m turn.Models) func(*Server) {
	return func(s *Server) { s.models = func(context.Context, string) (turn.Models, error) { return m, nil } }
}

var mic = map[string]int{"rate": 16000, "width": 2, "channels": 1}

// record sends audio-start, two chunks and (unless open) audio-stop.
func (c *client) record(stop bool) {
	c.t.Helper()
	c.send("audio-start", mic)
	for _, b := range []byte{1, 2} {
		ev, err := wyoming.New("audio-chunk", mic)
		if err != nil {
			c.t.Fatal(err)
		}
		ev.Payload = []byte{b, b}
		if err := wyoming.Write(c.conn, ev); err != nil {
			c.t.Fatal(err)
		}
	}
	if stop {
		c.send("audio-stop", nil)
	}
}

// types reads events until want (inclusive) and returns their types, with state values.
func (c *client) types(want string) []string {
	c.t.Helper()
	var got []string
	for range 50 {
		ev := c.next()
		name := ev.Type
		if ev.Type == "alfred-state" {
			var d struct{ State string }
			_ = ev.Decode(&d)
			name = "state " + d.State
		}
		got = append(got, name)
		if name == want {
			return got
		}
	}
	c.t.Fatalf("no %s in %v", want, got)
	return nil
}

func connect(t *testing.T, opts ...func(*Server)) (*harness, *client) {
	t.Helper()
	h := start(t, opts...)
	c := h.dial()
	c.hello("tok-desk", "0.1.0")
	c.welcome()
	return h, c
}

// The models of a turn are loaded for the device that spoke (its conversation, T15b).
func TestModelsGetTheDeviceID(t *testing.T) {
	ids := make(chan string, 1)
	_, c := connect(t, func(s *Server) {
		s.models = func(_ context.Context, deviceID string) (turn.Models, error) {
			ids <- deviceID
			return nil, &turn.NotConfiguredError{Job: "full model"}
		}
	})
	c.record(true)
	select {
	case id := <-ids:
		if id != "dev_desk" {
			t.Fatalf("device ID = %q", id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("models not loaded")
	}
}

// onTurn collects the records the server hands to OnTurn.
func onTurn(records chan<- string) func(*Server) {
	return func(s *Server) {
		s.OnTurn = func(deviceID string, r turn.Record) { records <- deviceID + " " + string(r.Path) + " " + r.Transcript }
	}
}

func nextRecord(t *testing.T, records <-chan string) string {
	t.Helper()
	select {
	case r := <-records:
		return r
	case <-time.After(2 * time.Second):
		t.Fatal("no turn record")
		return ""
	}
}

func TestVoiceTurn(t *testing.T) {
	m := &fakeModels{}
	records := make(chan string, 4)
	_, c := connect(t, withModels(m), onTurn(records))
	c.record(true)
	if r := nextRecord(t, records); r != "dev_desk full-model Turn on the lights" {
		t.Errorf("record = %q", r)
	}
	got := strings.Join(c.types("state idle"), " ")
	if got != "state listening state thinking alfred-text state speaking audio-start audio-chunk audio-stop state idle" {
		t.Fatalf("events = %s", got)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !bytes.Equal(m.heard, []byte{1, 1, 2, 2}) || m.format.Rate != 16000 {
		t.Fatalf("heard %v at %+v", m.heard, m.format)
	}
}

// Barge-in (PROTOCOL.md 5): a new audio-start stops the answer with audio-stop, then listening.
func TestBargeIn(t *testing.T) {
	m := &fakeModels{slowSpeak: true, cancelled: make(chan struct{})}
	records := make(chan string, 4)
	_, c := connect(t, withModels(m), onTurn(records))
	c.record(true)
	c.types("audio-chunk") // Alfred is speaking
	c.send("audio-start", mic)
	if got := strings.Join(c.types("state listening"), " "); got != "audio-stop state listening" {
		t.Fatalf("after barge-in: %s", got)
	}
	select {
	case <-m.cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("the running answer was not cancelled")
	}
	// The interrupted turn is recorded too.
	if r := nextRecord(t, records); r != "dev_desk full-model Turn on the lights" {
		t.Errorf("record = %q", r)
	}
	// The new recording is a normal turn.
	m.slowSpeak = false
	c.send("audio-stop", nil)
	c.types("state idle")
}

func TestTurnNotConfigured(t *testing.T) {
	_, c := connect(t) // noModels
	c.record(true)
	if got := strings.Join(c.types("state idle"), " "); got != "state listening error state idle" {
		t.Fatalf("events = %s", got)
	}
}

func TestRecordingLimits(t *testing.T) {
	_, c := connect(t, withModels(&fakeModels{}), func(s *Server) { s.maxRecording = 100 * time.Microsecond }) // 3 bytes at 16 kHz
	c.record(false)                                                                                            // 4 bytes > 2
	if got := strings.Join(c.types("state idle"), " "); got != "state listening error state idle" {
		t.Fatalf("too long: %s", got)
	}
	c.send("audio-stop", nil) // ignored: nothing is recording

	c.send("audio-start", map[string]int{"rate": 16000, "width": 1, "channels": 1})
	ev := c.next()
	var d struct{ Code string }
	if err := ev.Decode(&d); err != nil || ev.Type != "error" || d.Code != "invalid_audio" {
		t.Fatalf("8-bit audio: got %s %s", ev.Type, ev.Data)
	}
}

func TestDisconnectCancelsTurn(t *testing.T) {
	m := &fakeModels{slowSpeak: true, cancelled: make(chan struct{})}
	_, c := connect(t, withModels(m))
	c.record(true)
	c.types("audio-chunk")
	_ = c.conn.Close()
	select {
	case <-m.cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("turn kept running after the device left")
	}
}
