// Package turn runs one voice turn: recorded speech → text → streamed answer →
// speech, sentence by sentence (PROTOCOL.md section 5).
package turn

import (
	"context"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/platteXDlol/alfred-server/internal/audio"
)

// Sink sends events to the device. Calls may come from two goroutines (text and audio).
type Sink interface {
	State(state string) error
	Text(delta string) error
	AudioStart(f audio.Format) error
	AudioChunk(pcm []byte) error
	AudioStop() error
	Error(code, message string) error
}

// Path is the route that answered a turn (contract: Turn.path).
type Path string

const (
	PathHomeAssistant Path = "home-assistant-intent"
	PathFastModel     Path = "fast-model"
	PathFullModel     Path = "full-model"
)

// Record is what a turn measured. Durations count from the end of speech (StartedAt);
// 0 = the stage was not reached. Path "" = no route answered (not stored).
type Record struct {
	StartedAt    time.Time
	Path         Path
	Transcript   string
	SpeechToText time.Duration
	FirstToken   time.Duration // first answer text sent to the device
	FirstAudio   time.Duration
	Total        time.Duration
}

// Models are the providers of one turn; the system prompt lives behind Answer.
type Models interface {
	Transcribe(ctx context.Context, pcm []byte, f audio.Format) (string, error)
	// Answer reports the route that started answering, also when it then fails.
	Answer(ctx context.Context, user string, onDelta func(string) error) (Path, error)
	Speak(ctx context.Context, text string) (audio.Format, io.ReadCloser, error)
}

// A voice reply must never hang on a failing provider.
const (
	sttTimeout = 30 * time.Second
	llmTimeout = 60 * time.Second
	ttsTimeout = 30 * time.Second // per sentence, including streaming its audio
)

// NotConfiguredError means a job has no model in the settings.
type NotConfiguredError struct{ Job string } // e.g. "full model"

func (e *NotConfiguredError) Error() string { return "No " + e.Job + " set. Choose one in Settings." }

// stageError names the failing step for the device's error message.
type stageError struct {
	stage string
	err   error
}

func (e *stageError) Error() string { return e.stage + " failed: " + e.err.Error() }
func (e *stageError) Unwrap() error { return e.err }

// Fail tells the device why the turn ended: error event, then state idle.
func Fail(s Sink, err error) {
	code := "provider_failed"
	if _, ok := errors.AsType[*NotConfiguredError](err); ok {
		code = "not_configured"
	}
	_ = s.Error(code, err.Error())
	_ = s.State("idle")
}

// Run answers one recording. It ends with state idle, or with error + idle when a
// provider fails. When ctx is cancelled (barge-in) it stops at once, ends running audio
// with audio-stop and returns ctx's error; the caller sends the next state.
// The record is filled in every case, as far as the turn got.
func Run(ctx context.Context, m Models, s Sink, pcm []byte, f audio.Format) (rec Record, err error) {
	rec.StartedAt = time.Now()
	defer func() { rec.Total = time.Since(rec.StartedAt) }()
	if len(pcm) == 0 {
		_ = s.State("idle") // the button was only tapped: nothing was said
		return rec, nil
	}
	_ = s.State("thinking")
	sttCtx, cancel := context.WithTimeout(ctx, sttTimeout)
	text, err := m.Transcribe(sttCtx, pcm, f)
	cancel()
	rec.SpeechToText = time.Since(rec.StartedAt)
	if ctx.Err() != nil {
		return rec, ctx.Err()
	}
	if err != nil {
		err = &stageError{"Speech to text", err}
		Fail(s, err)
		return rec, err
	}
	if text = strings.TrimSpace(text); text == "" {
		_ = s.State("idle") // nothing was said
		return rec, nil
	}
	rec.Transcript = text

	turnCtx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	sentences := make(chan string, 16)
	sp := &speaker{m: m, s: s, start: rec.StartedAt}
	spoken := make(chan error, 1)
	go func() {
		err := sp.run(turnCtx, sentences)
		if err != nil {
			stop(err) // ends the answer stream too
		}
		spoken <- err
	}()

	llmErr := answer(turnCtx, m, s, text, sentences, &rec)
	close(sentences)
	if llmErr != nil {
		stop(llmErr)
	}
	ttsErr := <-spoken
	rec.FirstAudio = sp.firstAudio
	if sp.started {
		_ = s.AudioStop()
	}
	switch {
	case ctx.Err() != nil:
		return rec, ctx.Err()
	case ttsErr != nil:
		err = &stageError{"Text to speech", ttsErr}
	case llmErr != nil:
		err = &stageError{"The language model", llmErr}
	default:
		_ = s.State("idle")
		return rec, nil
	}
	Fail(s, err)
	return rec, err
}

// answer streams the model's text to the device and hands complete sentences to the
// speaker; it notes the route and the first text in rec.
func answer(ctx context.Context, m Models, s Sink, text string, sentences chan<- string, rec *Record) error {
	llmCtx, cancel := context.WithTimeout(ctx, llmTimeout)
	defer cancel()
	send := func(sentence string) error {
		select {
		case sentences <- sentence:
			return nil
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}
	var pending string
	started := false
	path, err := m.Answer(llmCtx, text, func(delta string) error {
		if rec.FirstToken == 0 && strings.TrimSpace(delta) != "" {
			rec.FirstToken = time.Since(rec.StartedAt)
		}
		_ = s.Text(delta)
		pending += delta
		if !started {
			clause, rest := firstClause(pending)
			if clause != "" {
				if err := send(clause); err != nil {
					return err
				}
				started, pending = true, rest
			}
		}
		done, rest := splitSentences(pending)
		pending = rest
		started = started || len(done) > 0
		for _, sentence := range done {
			if err := send(sentence); err != nil {
				return err
			}
		}
		return nil
	})
	rec.Path = path
	if err != nil {
		return err
	}
	if last := strings.TrimSpace(pending); last != "" {
		return send(last)
	}
	return nil
}

// speaker turns sentences into audio for the device, one after the other.
type speaker struct {
	m       Models
	s       Sink
	started bool // audio-start was sent; read only after run returned
	format  audio.Format

	start      time.Time     // end of speech
	firstAudio time.Duration // since start; read only after run returned
}

func (sp *speaker) run(ctx context.Context, sentences <-chan string) error {
	for sentence := range sentences {
		if err := sp.say(ctx, sentence); err != nil {
			return err
		}
	}
	return nil
}

func (sp *speaker) say(ctx context.Context, text string) error {
	ctx, cancel := context.WithTimeout(ctx, ttsTimeout)
	defer cancel()
	f, pcm, err := sp.m.Speak(ctx, text)
	if err != nil {
		return err
	}
	defer func() { _ = pcm.Close() }()
	switch {
	case !sp.started:
		_ = sp.s.State("speaking")
		_ = sp.s.AudioStart(f)
		sp.started, sp.format = true, f
	case f != sp.format: // a provider may change the rate between sentences
		_ = sp.s.AudioStop()
		_ = sp.s.AudioStart(f)
		sp.format = f
	}
	frame := max(int(f.Width)*int(f.Channels), 1)
	chunk := make([]byte, max(f.BytesPerSecond()/10/frame, 1)*frame) // 100 ms
	for {
		n, err := io.ReadFull(pcm, chunk)
		if n -= n % frame; n > 0 {
			if sp.firstAudio == 0 {
				sp.firstAudio = time.Since(sp.start)
			}
			if err := sp.s.AudioChunk(chunk[:n]); err != nil {
				return err
			}
		}
		switch {
		case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
			return nil
		case err != nil:
			return err
		}
	}
}

const (
	minSentence = 10  // shorter pieces ("Yes.") wait for the next sentence
	maxSentence = 250 // a sentence that never ends is cut at a space
	minClause   = 25  // a shorter first clause would be spoken before the next piece is rendered
)

// firstClause cuts the start of an answer at a comma, semicolon or colon: many text-to-speech
// servers send nothing until the whole piece is rendered, so a short first piece is heard sooner.
// It returns "" while there is no good cut or when a complete sentence is ready anyway.
func firstClause(text string) (string, string) {
	if done, _ := splitSentences(text); len(done) > 0 {
		return "", text
	}
	for i := minClause - 1; i < len(text)-1; i++ {
		if strings.IndexByte(",;:", text[i]) >= 0 && text[i+1] == ' ' && len(strings.TrimSpace(text[i+1:])) >= minSentence {
			return strings.TrimSpace(text[:i+1]), strings.TrimLeft(text[i+1:], " ")
		}
	}
	return "", text
}

// splitSentences returns the complete sentences at the start of text and the rest.
// A sentence ends at . ! or ? (after closing quotes) followed by whitespace, or at a newline.
func splitSentences(text string) ([]string, string) {
	var out []string
	start := 0
	for i := 0; i < len(text); i++ {
		end := -1
		switch text[i] {
		case '\n':
			end = i
		case '.', '!', '?':
			j := i + 1
			for j < len(text) && strings.IndexByte(`"')`, text[j]) >= 0 {
				j++
			}
			if j < len(text) && (text[j] == ' ' || text[j] == '\n') {
				end = j
			}
		}
		if end < 0 {
			continue
		}
		if s := strings.TrimSpace(text[start:end]); len(s) >= minSentence {
			out = append(out, s)
			start = end + 1
		}
		i = end
	}
	rest := text[start:]
	for len(rest) > maxSentence {
		cut := strings.LastIndexByte(rest[:maxSentence], ' ')
		if cut <= 0 {
			cut = maxSentence
		}
		out = append(out, strings.TrimSpace(rest[:cut]))
		rest = strings.TrimLeft(rest[cut:], " ")
	}
	return out, rest
}
