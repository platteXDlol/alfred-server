package configured

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/platteXDlol/alfred-server/internal/audio"
	"github.com/platteXDlol/alfred-server/internal/provider"
	"github.com/platteXDlol/alfred-server/internal/settings"
	"github.com/platteXDlol/alfred-server/internal/turn"
	"github.com/platteXDlol/alfred-server/internal/voices"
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

type fakeVoices map[string]voices.Voice

func (f fakeVoices) Get(_ context.Context, id string) (voices.Voice, error) {
	if v, ok := f[id]; ok {
		return v, nil
	}
	return voices.Voice{}, voices.ErrNotFound
}

func (f fakeVoices) Audio(ctx context.Context, id string) ([]byte, error) {
	if _, err := f.Get(ctx, id); err != nil {
		return nil, err
	}
	if id == "voice_long" {
		return make([]byte, 15*48000), nil
	}
	return []byte{1, 0, 2, 0}, nil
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
		_, err := Load(context.Background(), fakeSettings{s: s}, fakeProviders{"prov_audio": {}, "prov_llm": {}}, nil, nil, nil, nil, "")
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

// T21: butler (the default) is word for word the T16 prompt, so existing installations sound as before.
func TestSystemPromptButlerUnchanged(t *testing.T) {
	s := complete()
	s.Personality = settings.PersonalitySetting{Preset: "butler", Text: "ignored"}
	want := `You are Jarvis, the user's personal butler and voice assistant at home. You are calm, loyal and discreet like a classic English butler: polite and slightly formal, with an occasional dry, understated wit. Never servile, never sarcastic towards the user, never preachy. Address the user as "Master". Your answers are spoken aloud: keep them short, usually one or two sentences, in plain sentences without markdown, lists, emojis or read-out URLs. Answer in the language the user speaks.`
	if p := systemPrompt(s); p != want {
		t.Errorf("butler prompt changed:\n%s", p)
	}
}

// T21: a preset replaces only the character; name, address, spoken and language rules stay.
func TestSystemPromptPresets(t *testing.T) {
	for preset, want := range map[string]string{"friendly": "warm", "brief": "as brief as possible", "custom": "A cheerful pirate."} {
		s := complete()
		s.Language = new("de")
		s.Personality = settings.PersonalitySetting{Preset: preset, Text: "A cheerful pirate."}
		p := systemPrompt(s)
		for _, w := range []string{want, "You are Jarvis", `"Master"`, "spoken aloud", "Always answer in German"} {
			if !strings.Contains(p, w) {
				t.Errorf("%s prompt lacks %q:\n%s", preset, w, p)
			}
		}
		if strings.Contains(p, "butler") {
			t.Errorf("%s prompt is still the butler:\n%s", preset, p)
		}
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
	}, w.mem, w.conv, nil, nil, testDevice)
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

func TestCustomVoiceIsSentWithEverySpeechRequest(t *testing.T) {
	var reqs []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		reqs = append(reqs, req)
		_, _ = w.Write([]byte{0, 0})
	}))
	defer srv.Close()
	ctx := context.Background()
	providers := fakeProviders{"prov_audio": provider.NewConn(provider.OpenAI, srv.URL, ""), "prov_llm": {}}
	w := newWorld(t, haNoHit)
	vs := fakeVoices{"voice_butler": {ID: "voice_butler", ReferenceText: "Good evening, sir."}, "voice_long": {ID: "voice_long", ReferenceText: "Too many words."}}
	wav, _ := audio.EncodeWAV([]byte{1, 0, 2, 0}, audio.VoiceFormat)

	s := complete()
	s.Models.TextToSpeech = &settings.ModelRef{ProviderID: "prov_audio", Model: "voxcpm2", CustomVoiceID: "voice_butler"}
	speak := func(s settings.Settings) map[string]any {
		t.Helper()
		reqs = nil
		m, err := Load(ctx, fakeSettings{s: s}, providers, w.mem, w.conv, vs, nil, testDevice)
		if err != nil {
			t.Fatal(err)
		}
		for _, sentence := range []string{"Good evening.", "Dinner is served."} {
			_, pcm, err := m.Speak(ctx, sentence)
			if err != nil {
				t.Fatal(err)
			}
			_ = pcm.Close()
		}
		if len(reqs) != 2 || !reflect.DeepEqual(reqs[0]["voice_ref"], reqs[1]["voice_ref"]) {
			t.Fatalf("requests = %v", reqs)
		}
		return reqs[1]
	}

	req := speak(s)
	if ref, _ := req["voice_ref"].(map[string]any); ref["data"] != base64.StdEncoding.EncodeToString(wav) || req["reference_text"] != "Good evening, sir." {
		t.Errorf("request = %v", req)
	}

	// Stored before recordings were cut to 14 s: VoxCPM2 refuses 15 s, and the text no longer fits.
	s.Models.TextToSpeech.CustomVoiceID = "voice_long"
	req = speak(s)
	ref, _ := req["voice_ref"].(map[string]any)
	data, _ := ref["data"].(string)
	if b, _ := base64.StdEncoding.DecodeString(data); len(b) != 14*48000+44 || req["reference_text"] != nil {
		t.Errorf("long voice: %d bytes, text %v", len(b), req["reference_text"])
	}

	// A voice that is gone (deleted during the turn) falls back to the provider's default voice.
	s.Models.TextToSpeech.CustomVoiceID = "voice_gone"
	if req := speak(s); req["voice_ref"] != nil || req["voice"] != nil {
		t.Errorf("fallback request = %v", req)
	}
}

// T38: the model may always think while it chooses tools (without it, follow-ups such as "And eggs"
// went wrong); while it words the answer from the results only when the setting is on.
func TestFullModelThinking(t *testing.T) {
	for _, thinking := range []bool{false, true} {
		w := newWorld(t, haNoHit)
		w.llmTodo = `{"action":"read"}` // a tool call, so there are two requests
		s := complete()
		s.Models.FullModelThinking = thinking
		m, err := w.load(t, s, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := runTurn(t, m); err != nil {
			t.Fatal(err)
		}
		if want := []bool{true, thinking}; !slices.Equal(w.llmThinks, want) {
			t.Errorf("fullModelThinking %v: requests may think = %v, want %v", thinking, w.llmThinks, want)
		}
	}
}
