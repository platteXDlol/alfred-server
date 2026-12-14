package turn

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/platteXDlol/alfred-server/internal/audio"
)

func TestSplitSentences(t *testing.T) {
	for _, tc := range []struct {
		in, sentences, rest string
	}{
		{"Good evening, sir. The lights", "Good evening, sir.", "The lights"},
		{"Done! Anything else? ", "Done! Anything else?", ""},
		{"It costs 3.50 euros", "", "It costs 3.50 euros"},
		{"Yes. Of course.\nSee you", "Yes. Of course.", "See you"}, // a short "Yes." waits for more
		{"Hi. ", "", "Hi. "}, // too short alone
		{"First line of the list\nSecond", "First line of the list", "Second"}, // a newline ends a sentence
		{`He said "go." Then left`, `He said "go."`, "Then left"},
	} {
		got, rest := splitSentences(tc.in)
		if strings.Join(got, "|") != tc.sentences || rest != tc.rest {
			t.Errorf("splitSentences(%q) = %q, %q; want %q, %q", tc.in, got, rest, tc.sentences, tc.rest)
		}
	}
	// A sentence that never ends is cut at a space, so speech can start.
	long := strings.Repeat("word ", 100)
	got, rest := splitSentences(long)
	if len(got) != 1 || len(got[0]) > maxSentence || !strings.HasPrefix(long, got[0]+" ") || len(got[0])+len(rest) < len(long)-2 {
		t.Errorf("long text: %q, rest %d chars", got, len(rest))
	}
}

// sink records what the device would receive.
type sink struct {
	mu     sync.Mutex
	events []string
}

func (s *sink) add(e string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, e)
	return nil
}
func (s *sink) State(st string) error            { return s.add("state " + st) }
func (s *sink) Text(d string) error              { return s.add("text " + d) }
func (s *sink) AudioStart(f audio.Format) error  { return s.add(fmt.Sprintf("audio-start %d", f.Rate)) }
func (s *sink) AudioChunk(pcm []byte) error      { return s.add(fmt.Sprintf("audio-chunk %d", len(pcm))) }
func (s *sink) AudioStop() error                 { return s.add("audio-stop") }
func (s *sink) Error(code, message string) error { return s.add("error " + code + ": " + message) }

func (s *sink) all() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.events)
}

func (s *sink) only(prefix string) []string {
	var out []string
	for _, e := range s.all() {
		if strings.HasPrefix(e, prefix) {
			out = append(out, e)
		}
	}
	return out
}

var tts = audio.Format{Rate: 24000, Width: 2, Channels: 1}

// models answers with fixed text; each spoken sentence is 250 ms of silence.
type models struct {
	transcript    string
	sttErr        error
	answer        []string // deltas
	answerErr     error
	speakErr      error
	beforeDelta   func(i int) // hook to pause the answer
	mu            sync.Mutex
	heard, spoken []string
}

func (m *models) Transcribe(_ context.Context, pcm []byte, f audio.Format) (string, error) {
	if len(pcm) == 0 || f.Rate != 16000 {
		return "", errors.New("bad audio")
	}
	return m.transcript, m.sttErr
}

func (m *models) Answer(ctx context.Context, user string, onDelta func(string) error) error {
	m.mu.Lock()
	m.heard = append(m.heard, user)
	m.mu.Unlock()
	for i, d := range m.answer {
		if m.beforeDelta != nil {
			m.beforeDelta(i)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := onDelta(d); err != nil {
			return err
		}
	}
	return m.answerErr
}

func (m *models) Speak(_ context.Context, text string) (audio.Format, io.ReadCloser, error) {
	m.mu.Lock()
	m.spoken = append(m.spoken, text)
	m.mu.Unlock()
	if m.speakErr != nil {
		return audio.Format{}, nil, m.speakErr
	}
	return tts, io.NopCloser(bytes.NewReader(make([]byte, tts.BytesPerSecond()/4))), nil
}

func (m *models) spokenNow() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.spoken)
}

var mic = audio.Format{Rate: 16000, Width: 2, Channels: 1}

// Acceptance (T8): given fake providers, when a device sends a turn, then it receives
// TTS audio and state events in order.
func TestTurnInOrder(t *testing.T) {
	m := &models{transcript: "Turn on the lights", answer: []string{"Of course", ", sir. The lights", " are on now."}}
	s := &sink{}
	if err := Run(context.Background(), m, s, []byte{0, 0}, mic); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(m.heard) != "[Turn on the lights]" {
		t.Errorf("LLM heard %v", m.heard)
	}
	if got := strings.Join(m.spoken, "|"); got != "Of course, sir.|The lights are on now." {
		t.Errorf("spoken = %s", got)
	}
	if got := s.only("state"); fmt.Sprint(got) != "[state thinking state speaking state idle]" {
		t.Errorf("states = %v", got)
	}
	if got := s.only("text"); strings.Join(got, "") != "text Of coursetext , sir. The lightstext  are on now." {
		t.Errorf("text = %v", got)
	}
	ev := s.all()
	start, stop := slices.Index(ev, "audio-start 24000"), slices.Index(ev, "audio-stop")
	// 2 sentences × 250 ms = 5 chunks of 100 ms (2 full + 1 half each... see chunk sizes below).
	chunks := s.only("audio-chunk")
	if start < 0 || stop < start || ev[len(ev)-1] != "state idle" || ev[0] != "state thinking" || len(chunks) != 6 {
		t.Fatalf("events = %v", ev)
	}
	if chunks[0] != "audio-chunk 4800" || chunks[2] != "audio-chunk 2400" {
		t.Errorf("chunks = %v, want 100 ms (4800 bytes) pieces", chunks)
	}
	if slices.Index(ev, "state speaking") > start {
		t.Errorf("speaking must come before audio-start: %v", ev)
	}
}

// The first sentence is spoken while the model is still writing the next one.
func TestFirstSentenceSpeaksBeforeAnswerEnds(t *testing.T) {
	m := &models{transcript: "Hi", answer: []string{"Good evening, sir. ", "How can I help?"}}
	m.beforeDelta = func(i int) {
		if i != 1 {
			return
		}
		for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			if len(m.spokenNow()) == 1 {
				return
			}
		}
		t.Error("first sentence was not spoken before the answer went on")
	}
	if err := Run(context.Background(), m, &sink{}, []byte{0, 0}, mic); err != nil {
		t.Fatal(err)
	}
}

func TestNothingHeard(t *testing.T) {
	m := &models{transcript: "  "}
	s := &sink{}
	if err := Run(context.Background(), m, s, []byte{0, 0}, mic); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(s.all()) != "[state thinking state idle]" || m.heard != nil {
		t.Fatalf("events = %v, heard %v", s.all(), m.heard)
	}
}

func TestFailuresSendErrorThenIdle(t *testing.T) {
	boom := errors.New("HTTP 401")
	for name, tc := range map[string]struct {
		m    *models
		want []string
	}{
		"speech to text": {&models{sttErr: boom}, []string{"state thinking", "error provider_failed: Speech to text failed: HTTP 401", "state idle"}},
		"language model": {&models{transcript: "Hi", answer: []string{"Well"}, answerErr: boom}, []string{"state thinking", "text Well", "error provider_failed: The language model failed: HTTP 401", "state idle"}},
		"text to speech": {&models{transcript: "Hi", answer: []string{"Good evening, sir."}, speakErr: boom}, []string{"state thinking", "text Good evening, sir.", "error provider_failed: Text to speech failed: HTTP 401", "state idle"}},
	} {
		s := &sink{}
		if err := Run(context.Background(), tc.m, s, []byte{0, 0}, mic); !errors.Is(err, boom) {
			t.Errorf("%s: err = %v", name, err)
		}
		if got := s.all(); fmt.Sprint(got) != fmt.Sprint(tc.want) {
			t.Errorf("%s: events = %v\nwant %v", name, got, tc.want)
		}
	}
}

// Barge-in: the caller cancels; audio that started is ended, no error and no idle are sent.
func TestCancelWhileSpeaking(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	s := &sink{}
	m := &models{transcript: "Hi", answer: []string{"First sentence here. ", "Second one."}}
	m.beforeDelta = func(i int) {
		if i == 1 {
			for len(s.only("audio-start")) == 0 {
				time.Sleep(5 * time.Millisecond)
			}
			cancel()
		}
	}
	if err := Run(ctx, m, s, []byte{0, 0}, mic); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	ev := s.all()
	if ev[len(ev)-1] != "audio-stop" || len(s.only("error")) > 0 || slices.Contains(ev, "state idle") {
		t.Fatalf("events = %v", ev)
	}
}

func TestFailMessage(t *testing.T) {
	s := &sink{}
	Fail(s, &NotConfiguredError{Job: "full model"})
	if fmt.Sprint(s.all()) != "[error not_configured: No full model set. Choose one in Settings. state idle]" {
		t.Fatalf("events = %v", s.all())
	}
}
