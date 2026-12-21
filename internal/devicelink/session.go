package devicelink

import (
	"context"
	"log/slog"
	"sync"

	"github.com/platteXDlol/alfred-server/internal/audio"
	"github.com/platteXDlol/alfred-server/internal/turn"
	"github.com/platteXDlol/alfred-server/internal/wyoming"
)

// session records the device's speech and runs one voice turn at a time (PROTOCOL.md 5).
// handle calls it from the connection's read loop only.
type session struct {
	s        *Server
	c        *conn
	deviceID string

	recording bool
	format    audio.Format
	pcm       []byte

	cancel context.CancelFunc // of the running turn, nil if none
	done   chan struct{}      // closed when the running turn has ended
}

// event handles one event after the welcome; unknown types are ignored (PROTOCOL.md 2).
func (se *session) event(ctx context.Context, ev wyoming.Event) {
	switch ev.Type {
	case "audio-start":
		se.stopTurn() // barge-in: the running answer ends with audio-stop
		var f audio.Format
		if err := ev.Decode(&f); err != nil || f.Width != 2 || f.Channels != 1 || f.Rate < 8000 || f.Rate > 48000 {
			se.recording = false
			_ = se.c.send("error", map[string]string{"code": "invalid_audio", "message": "Microphone audio must be 16-bit mono PCM at 8 to 48 kHz."})
			return
		}
		se.recording, se.format, se.pcm = true, f, nil
		_ = se.c.send("alfred-state", map[string]string{"state": "listening"})
	case "audio-chunk":
		if !se.recording {
			return
		}
		se.pcm = append(se.pcm, ev.Payload...)
		if limit := int(se.s.maxRecording.Seconds() * float64(se.format.BytesPerSecond())); len(se.pcm) > limit {
			se.recording, se.pcm = false, nil
			_ = se.c.send("error", map[string]string{"code": "recording_too_long", "message": "The recording is longer than " + se.s.maxRecording.String() + "."})
			_ = se.c.send("alfred-state", map[string]string{"state": "idle"})
		}
	case "audio-stop":
		if !se.recording {
			return
		}
		se.recording = false
		se.startTurn(ctx, se.pcm, se.format)
		se.pcm = nil
	}
}

func (se *session) startTurn(ctx context.Context, pcm []byte, f audio.Format) {
	ctx, se.cancel = context.WithCancel(ctx)
	se.done = make(chan struct{})
	go func(done chan struct{}) {
		defer close(done)
		sink := &deviceSink{c: se.c}
		models, err := se.s.models(ctx, se.deviceID)
		if err != nil {
			turn.Fail(sink, err)
			return
		}
		rec, err := turn.Run(ctx, models, sink, pcm, f)
		if err != nil && ctx.Err() == nil {
			slog.Warn("voice turn failed", "device", se.deviceID, "err", err)
		}
		if se.s.OnTurn != nil {
			se.s.OnTurn(se.deviceID, rec)
		}
	}(se.done)
}

// stopTurn cancels the running turn and waits until it has sent its last event.
func (se *session) stopTurn() {
	if se.cancel == nil {
		return
	}
	se.cancel()
	<-se.done
	se.cancel, se.done = nil, nil
}

// deviceSink sends a turn's events to the device.
type deviceSink struct {
	c  *conn
	mu sync.Mutex
	f  audio.Format // of the running TTS audio, repeated in every audio-chunk
}

func (d *deviceSink) State(state string) error {
	return d.c.send("alfred-state", map[string]string{"state": state})
}

func (d *deviceSink) Text(delta string) error {
	return d.c.send("alfred-text", map[string]string{"delta": delta})
}

func (d *deviceSink) AudioStart(f audio.Format) error {
	d.mu.Lock()
	d.f = f
	d.mu.Unlock()
	return d.c.send("audio-start", f)
}

func (d *deviceSink) AudioChunk(pcm []byte) error {
	d.mu.Lock()
	f := d.f
	d.mu.Unlock()
	ev, err := wyoming.New("audio-chunk", f)
	if err != nil {
		return err
	}
	ev.Payload = pcm
	return d.c.write(ev)
}

func (d *deviceSink) AudioStop() error { return d.c.send("audio-stop", nil) }

func (d *deviceSink) Error(code, message string) error {
	return d.c.send("error", map[string]string{"code": code, "message": message})
}
