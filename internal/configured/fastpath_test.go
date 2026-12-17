package configured

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/platteXDlol/alfred-server/internal/audio"
	"github.com/platteXDlol/alfred-server/internal/provider"
	"github.com/platteXDlol/alfred-server/internal/settings"
	"github.com/platteXDlol/alfred-server/internal/turn"
)

// sink records what a device would get and when the first audio arrived.
type sink struct {
	mu         sync.Mutex
	text       strings.Builder
	firstAudio time.Time
	errCode    string
}

func (s *sink) State(string) error { return nil }
func (s *sink) Text(d string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.text.WriteString(d)
	return nil
}
func (s *sink) AudioStart(audio.Format) error { return nil }
func (s *sink) AudioChunk([]byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.firstAudio.IsZero() {
		s.firstAudio = time.Now()
	}
	return nil
}
func (s *sink) AudioStop() error { return nil }
func (s *sink) Error(code, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.errCode = code
	return nil
}

// world is a fake HA (/ha), audio provider (/audio) and LLM (/llm) in one server.
type world struct {
	srv      *httptest.Server
	haAnswer string // body of /api/conversation/process
	llmCalls int
}

func newWorld(t *testing.T, haAnswer string) *world {
	t.Helper()
	w := &world{haAnswer: haAnswer}
	w.srv = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ha/api/conversation/process":
			_, _ = rw.Write([]byte(w.haAnswer))
		case "/audio/v1/audio/transcriptions":
			_, _ = rw.Write([]byte(`{"text":"Turn on the kitchen light"}`))
		case "/audio/v1/audio/speech":
			_, _ = rw.Write(make([]byte, 4800))
		case "/llm/v1/chat/completions":
			w.llmCalls++
			_, _ = rw.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"From the model.\"}}]}\n\ndata: [DONE]\n\n"))
		default:
			http.NotFound(rw, r)
		}
	}))
	t.Cleanup(w.srv.Close)
	return w
}

func (w *world) load(t *testing.T, s settings.Settings, haURL string) (*Models, error) {
	t.Helper()
	return Load(context.Background(), fakeSettings{s: s, ha: settings.HAConnection{URL: haURL, Token: "tok"}}, fakeProviders{
		"prov_audio": provider.NewConn(provider.OpenAI, w.srv.URL+"/audio", ""),
		"prov_llm":   provider.NewConn(provider.OpenAI, w.srv.URL+"/llm", ""),
	})
}

func runTurn(t *testing.T, m *Models) (*sink, time.Duration, error) {
	t.Helper()
	s := &sink{}
	start := time.Now()
	err := turn.Run(context.Background(), m, s, make([]byte, 3200), audio.Format{Rate: 16000, Width: 2, Channels: 1})
	if s.firstAudio.IsZero() {
		return s, 0, err
	}
	return s, s.firstAudio.Sub(start), err
}

const (
	haDone  = `{"response":{"response_type":"action_done","speech":{"plain":{"speech":"Turned on the kitchen light."}}}}`
	haNoHit = `{"response":{"response_type":"error","speech":{"plain":{"speech":"Sorry, I couldn't understand that"}},"data":{"code":"no_intent_match"}}}`
)

// Given fakes, then intent + HA call + reply start < 300 ms server time.
func TestHomeAssistantHandlesTheCommand(t *testing.T) {
	w := newWorld(t, haDone)
	m, err := w.load(t, complete(), w.srv.URL+"/ha")
	if err != nil {
		t.Fatal(err)
	}
	s, firstAudio, err := runTurn(t, m)
	if err != nil {
		t.Fatal(err)
	}
	if s.text.String() != "Turned on the kitchen light." || w.llmCalls != 0 {
		t.Fatalf("text %q, llm calls %d; want HA's reply and no model call", s.text.String(), w.llmCalls)
	}
	t.Logf("first audio after %s", firstAudio)
	if firstAudio <= 0 || firstAudio > 300*time.Millisecond {
		t.Fatalf("first audio after %s, want < 300 ms", firstAudio)
	}
}

// Unhandled text continues to the model; so does everything when HA is down or not set up.
func TestUnhandledTextGoesToTheModel(t *testing.T) {
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	for name, haURL := range map[string]func(w *world) string{
		"no intent": func(w *world) string { return w.srv.URL + "/ha" },
		"HA down":   func(*world) string { return down.URL },
		"not set":   func(*world) string { return "" },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, haNoHit)
			m, err := w.load(t, complete(), haURL(w))
			if err != nil {
				t.Fatal(err)
			}
			s, _, err := runTurn(t, m)
			if err != nil || s.text.String() != "From the model." || w.llmCalls != 1 {
				t.Fatalf("err %v, text %q, llm calls %d", err, s.text.String(), w.llmCalls)
			}
		})
	}
}

// With Home Assistant set up, the full model is optional: needed only when HA does not handle the text.
func TestFullModelOptionalWithHomeAssistant(t *testing.T) {
	st := complete()
	st.Models.FullModel = nil

	w := newWorld(t, haDone)
	m, err := w.load(t, st, w.srv.URL+"/ha")
	if err != nil {
		t.Fatalf("Load without full model but with HA: %v", err)
	}
	if s, _, err := runTurn(t, m); err != nil || s.text.String() != "Turned on the kitchen light." {
		t.Fatalf("handled by HA: err %v, text %q", err, s.text.String())
	}

	w.haAnswer = haNoHit
	s, _, err := runTurn(t, m)
	if nc, ok := errors.AsType[*turn.NotConfiguredError](err); !ok || nc.Job != "full model" || s.errCode != "not_configured" {
		t.Fatalf("not handled: err %v, device error %q", err, s.errCode)
	}
}
