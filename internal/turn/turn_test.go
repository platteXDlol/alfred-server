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

// T30: the first piece may end at a comma, so speech starts before the whole sentence is there.
func TestFirstClause(t *testing.T) {
	for _, tc := range []struct{ in, clause, rest string }{
		{"Napoleon was a French general, who ruled Europe", "Napoleon was a French general,", "who ruled Europe"},
		{"Napoleon was a French general, who", "", "Napoleon was a French general, who"},                                                                           // wait: too little after the comma
		{"Quite well, thank you for asking", "", "Quite well, thank you for asking"},                                                                               // too short: its audio would run out
		{"I trust the day is treating you well, Sir. How are you?", "", "I trust the day is treating you well, Sir. How are you?"},                                 // never "Sir." alone
		{"The house has a value of 1,000,000 francs", "", "The house has a value of 1,000,000 francs"},                                                             // a number
		{"Good evening, sir. The lights in the kitchen are on, the others are off", "", "Good evening, sir. The lights in the kitchen are on, the others are off"}, // a sentence is ready
	} {
		if clause, rest := firstClause(tc.in); clause != tc.clause || rest != tc.rest {
			t.Errorf("firstClause(%q) = %q, %q; want %q, %q", tc.in, clause, rest, tc.clause, tc.rest)
		}
	}
}

// Only the start of an answer is cut at a comma; later sentences stay whole and sound natural.
func TestOnlyFirstPieceIsCutAtComma(t *testing.T) {
	m := &models{transcript: "Hi", answer: []string{
		"Napoleon was a French general, ", "who ruled much ", "of Europe. ", "He was born on Corsica in 1769, and he died in 1821."}}
	if _, err := Run(context.Background(), m, &sink{}, []byte{0, 0}, mic); err != nil {
		t.Fatal(err)
	}
	want := "Napoleon was a French general,|who ruled much of Europe.|He was born on Corsica in 1769, and he died in 1821."
	if got := strings.Join(m.spoken, "|"); got != want {
		t.Errorf("spoken = %s\nwant     %s", got, want)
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
	path          Path        // the route Answer reports
	sttDelay      time.Duration
	answerDelay   time.Duration // before the first delta
	mu            sync.Mutex
	heard, spoken []string
}

func (m *models) Transcribe(_ context.Context, pcm []byte, f audio.Format) (string, error) {
	if len(pcm) == 0 || f.Rate != 16000 {
		return "", errors.New("bad audio")
	}
	time.Sleep(m.sttDelay)
	return m.transcript, m.sttErr
}

func (m *models) Answer(ctx context.Context, user string, onDelta func(string) error) (Path, error) {
	m.mu.Lock()
	m.heard = append(m.heard, user)
	m.mu.Unlock()
	time.Sleep(m.answerDelay)
	for i, d := range m.answer {
		if m.beforeDelta != nil {
			m.beforeDelta(i)
		}
		if err := ctx.Err(); err != nil {
			return m.path, err
		}
		if err := onDelta(d); err != nil {
			return m.path, err
		}
	}
	return m.path, m.answerErr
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
	if _, err := Run(context.Background(), m, s, []byte{0, 0}, mic); err != nil {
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
	if _, err := Run(context.Background(), m, &sink{}, []byte{0, 0}, mic); err != nil {
		t.Fatal(err)
	}
}

func TestNothingHeard(t *testing.T) {
	m := &models{transcript: "  "}
	s := &sink{}
	if _, err := Run(context.Background(), m, s, []byte{0, 0}, mic); err != nil {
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
		if _, err := Run(context.Background(), tc.m, s, []byte{0, 0}, mic); !errors.Is(err, boom) {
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
	if _, err := Run(ctx, m, s, []byte{0, 0}, mic); !errors.Is(err, context.Canceled) {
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

// T17: the record has the route, the transcript and the times since the end of speech.
func TestRecord(t *testing.T) {
	m := &models{transcript: " Hi ", answer: []string{"Good evening, sir."}, path: PathFullModel,
		sttDelay: 30 * time.Millisecond, answerDelay: 40 * time.Millisecond}
	before := time.Now()
	r, err := Run(context.Background(), m, &sink{}, []byte{0, 0}, mic)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%+v", r)
	if r.Path != PathFullModel || r.Transcript != "Hi" || r.StartedAt.Before(before) || r.StartedAt.After(before.Add(10*time.Millisecond)) {
		t.Fatalf("record = %+v", r)
	}
	ms := 10 * time.Millisecond // scheduling slack
	if r.SpeechToText < 30*time.Millisecond || r.SpeechToText > 30*time.Millisecond+ms ||
		r.FirstToken < 70*time.Millisecond || r.FirstToken > 70*time.Millisecond+2*ms ||
		r.FirstAudio < r.FirstToken || r.Total < r.FirstAudio {
		t.Fatalf("timings = %+v", r)
	}
}

// A route that started is recorded even if the turn then fails or is cut off;
// a turn without a route has no path (and is not stored).
func TestRecordOnFailure(t *testing.T) {
	boom := errors.New("HTTP 500")
	r, _ := Run(context.Background(), &models{transcript: "Hi", answer: []string{"Well"}, answerErr: boom, path: PathFastModel}, &sink{}, []byte{0, 0}, mic)
	if r.Path != PathFastModel || r.FirstToken == 0 || r.FirstAudio != 0 || r.Total < r.FirstToken {
		t.Errorf("model failed: %+v", r)
	}
	r, _ = Run(context.Background(), &models{sttErr: boom}, &sink{}, []byte{0, 0}, mic)
	if r.Path != "" || r.Total == 0 {
		t.Errorf("speech to text failed: %+v", r)
	}
	r, _ = Run(context.Background(), &models{transcript: " "}, &sink{}, []byte{0, 0}, mic)
	if r.Path != "" {
		t.Errorf("nothing heard: %+v", r)
	}

	ctx, cancel := context.WithCancel(context.Background())
	s := &sink{}
	m := &models{transcript: "Hi", answer: []string{"First sentence here. ", "Second one."}, path: PathHomeAssistant}
	m.beforeDelta = func(i int) {
		if i == 1 {
			for len(s.only("audio-start")) == 0 {
				time.Sleep(5 * time.Millisecond)
			}
			cancel()
		}
	}
	r, _ = Run(ctx, m, s, []byte{0, 0}, mic)
	if r.Path != PathHomeAssistant || r.FirstAudio == 0 || r.Total < r.FirstAudio {
		t.Errorf("barge-in: %+v", r)
	}
}

// T40: a button tapped too briefly gives an empty recording. Speech to text answers HTTP 500 to it;
// nothing was said, so nothing is asked and no error is shown.
func TestEmptyRecording(t *testing.T) {
	m := &models{transcript: "never"}
	s := &sink{}
	if _, err := Run(context.Background(), m, s, nil, mic); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(s.all()); got != "[state idle]" || m.heard != nil {
		t.Errorf("events = %s, heard %v", got, m.heard)
	}
}
