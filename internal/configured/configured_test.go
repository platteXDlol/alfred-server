package configured

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/platteXDlol/alfred-server/internal/audio"
	"github.com/platteXDlol/alfred-server/internal/provider"
	"github.com/platteXDlol/alfred-server/internal/settings"
	"github.com/platteXDlol/alfred-server/internal/turn"
)

type fakeSettings struct {
	s      settings.Settings
	ha     settings.HAConnection
	search settings.SearchConnection
}

func (f fakeSettings) Get(context.Context) (settings.Settings, error) { return f.s, nil }
func (f fakeSettings) HomeAssistant(context.Context) (settings.HAConnection, error) {
	return f.ha, nil
}
func (f fakeSettings) Search(context.Context) (settings.SearchConnection, error) {
	return f.search, nil
}

type fakeProviders map[string]provider.Conn

func (f fakeProviders) Conn(_ context.Context, id string) (provider.Conn, error) {
	if c, ok := f[id]; ok {
		return c, nil
	}
	return provider.Conn{}, provider.ErrNotFound
}

func ref(p, m, v string) *settings.ModelRef {
	return &settings.ModelRef{ProviderID: p, Model: m, Voice: v}
}

func complete() settings.Settings {
	s := settings.Settings{AssistantName: "Jarvis", FormOfAddress: "Master", SessionIdleMinutes: 15}
	s.Models.SpeechToText = ref("prov_audio", "whisper", "")
	s.Models.TextToSpeech = ref("prov_audio", "kokoro", "bm_george")
	s.Models.FullModel = ref("prov_llm", "qwen", "")
	return s
}

func TestMissingModel(t *testing.T) {
	for job, clear := range map[string]func(*settings.Settings){
		"speech-to-text model": func(s *settings.Settings) { s.Models.SpeechToText = nil },
		"full model":           func(s *settings.Settings) { s.Models.FullModel = nil },
		"text-to-speech model": func(s *settings.Settings) { s.Models.TextToSpeech = nil },
	} {
		s := complete()
		clear(&s)
		_, err := Load(context.Background(), fakeSettings{s: s}, fakeProviders{"prov_audio": {}, "prov_llm": {}}, nil, nil, "")
		if nc, ok := errors.AsType[*turn.NotConfiguredError](err); !ok || nc.Job != job {
			t.Errorf("without %s: err = %v", job, err)
		}
	}
}

// T16: the built-in butler, with name, form of address and the language rule.
func TestSystemPrompt(t *testing.T) {
	s := complete()
	p := systemPrompt(s)
	for _, want := range []string{"You are Jarvis", "butler", "dry", `"Master"`, "spoken", "short", "Answer in the language the user speaks"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q:\n%s", want, p)
		}
	}
	s.FormOfAddress = ""
	if p := systemPrompt(s); strings.Contains(p, "Address the user") {
		t.Errorf("empty form of address is still in the prompt: %q", p)
	}
	s.Language = new("de")
	if p := systemPrompt(s); !strings.Contains(p, "Always answer in German") || strings.Contains(p, "Answer in the language the user speaks") {
		t.Errorf("language de: %q", p)
	}
	s.Language = new("fi") // no name built in: the code is enough for a model
	if p := systemPrompt(s); !strings.Contains(p, `Always answer in the language with the ISO 639-1 code "fi"`) {
		t.Errorf("language fi: %q", p)
	}
}

// Each job reaches its own provider with its model and the voice from the settings.
func TestModelsCallTheConfiguredProviders(t *testing.T) {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/audio/v1/audio/transcriptions":
			calls = append(calls, "stt "+r.FormValue("model"))
			_, _ = w.Write([]byte(`{"text":"Hello"}`))
		case "/audio/v1/audio/speech":
			var req map[string]string
			_ = json.NewDecoder(r.Body).Decode(&req)
			calls = append(calls, "tts "+req["model"]+" "+req["voice"])
			_, _ = w.Write([]byte{0, 0})
		case "/llm/v1/chat/completions":
			var req struct {
				Model    string
				Messages []map[string]string
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			calls = append(calls, "llm "+req.Model+" "+req.Messages[0]["role"]+" "+req.Messages[1]["content"])
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"Hi\"}}]}\n\ndata: [DONE]\n\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	w := newWorld(t, haNoHit)
	ctx := context.Background()
	m, err := Load(ctx, fakeSettings{s: complete()}, fakeProviders{
		"prov_audio": provider.NewConn(provider.OpenAI, srv.URL+"/audio", ""),
		"prov_llm":   provider.NewConn(provider.OpenAI, srv.URL+"/llm", ""),
	}, w.mem, w.conv, testDevice)
	if err != nil {
		t.Fatal(err)
	}
	if text, err := m.Transcribe(ctx, []byte{0, 0}, audio.Format{Rate: 16000, Width: 2, Channels: 1}); err != nil || text != "Hello" {
		t.Fatalf("Transcribe = %q, %v", text, err)
	}
	if path, err := m.Answer(ctx, "Hello", func(string) error { return nil }); err != nil || path != turn.PathFullModel {
		t.Fatal(path, err)
	}
	_, pcm, err := m.Speak(ctx, "Hi")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(pcm)
	_ = pcm.Close()
	if got := strings.Join(calls, " | "); got != "stt whisper | llm qwen system Hello | tts kokoro bm_george" {
		t.Fatalf("calls = %s", got)
	}
}
