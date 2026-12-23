package configured

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/platteXDlol/alfred-server/internal/flashcards"

	"github.com/platteXDlol/alfred-server/internal/weather"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/platteXDlol/alfred-server/internal/audio"
	"github.com/platteXDlol/alfred-server/internal/conversations"
	"github.com/platteXDlol/alfred-server/internal/db"
	"github.com/platteXDlol/alfred-server/internal/memory"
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
	path       turn.Path // the route turn.Run recorded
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

// world is a fake HA (/ha: REST + MCP), audio provider (/audio), full model (/llm)
// and fast model (/fast) in one server.
type world struct {
	srv        *httptest.Server
	haAnswer   string            // body of /api/conversation/process
	haReplies  map[string]string // body per sentence, before haAnswer
	haTexts    []string          // sentences sent to /api/conversation/process
	haLanguage string            // language of the last /api/conversation/process request
	llmCalls   int

	heard           string   // what speech to text understands ("" = "Turn on the kitchen light")
	mcpFail         string   // "tools/list" or "tools/call": HA answers 500 to it
	haCalls         []string // tool calls HA received
	fastReply       string   // the fast model's answer to its tool request (OpenAI JSON)
	fastCalls       []string // "tools" or the prompt of the streamed second call
	fastSecond      string   // SSE body of the streamed second call ("" = "The lamp is off.")
	fastSecondTools int      // tools offered in the streamed second call

	search      settings.SearchConnection // empty = web search not set up
	llmSearch   string                    // the full model calls web_search with this query
	llmRejects  bool                      // the full model answers 400 to requests with tools
	llmRequests []string                  // per full-model request: "tools <n>: <last message>"
	searxStatus int                       // SearXNG answer status (0 = 200)
	searxDelay  time.Duration             // SearXNG answers after this long

	mem         *memory.Store        // the real store on a temporary database
	conv        *conversations.Store // the real store on the same database
	llmMsgs     []llmMsg             // messages of the last full-model request
	llmContext  int                  // /llm/v1/models reports this max_model_len (0 = 404)
	llmMemory   string               // the full model calls memory with these JSON arguments
	llmRecall   string               // the full model calls session_search with this query
	llmWeather  bool                 // the full model calls weather
	llmTodo     string               // the full model calls todo_list with these JSON arguments
	llmQuiz     string               // the full model calls this quiz tool: "name args"
	llmToolText string               // the full model says this before its tool calls
	llmThinks   []bool               // per full-model request: may it think?
	llmHome     string               // the full model calls home_state with these JSON arguments
	llmCommand  string               // the full model calls home_assistant with this request
	llmSteps    []string             // tool calls (OpenAI JSON) the full model makes one step after the other
	llmPast     []string             // tool calls and results in the history of the last request with tools
	cards       *flashcards.Store    // the real store on the same database
	quiz        *flashcards.Quizzes
	ha          *mcp.Server // the fake Home Assistant, to add tools
	meteoStatus int         // Open-Meteo forecast answer status (0 = 200)
	meteoCalls  int         // forecast requests Open-Meteo received
	llmSystem   string      // system prompt of the last full-model request
	fastSystem  string      // system prompt of the last fast-model request
}

type llmMsg struct{ Role, Content string }

const testDevice = "dev_test"

func newWorld(t *testing.T, haAnswer string) *world {
	t.Helper()
	d, err := db.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	w := &world{haAnswer: haAnswer, mem: memory.NewStore(d), conv: conversations.NewStore(d), cards: flashcards.NewStore(d)}
	w.quiz = flashcards.NewQuizzes(w.cards)
	ha := mcp.NewServer(&mcp.Implementation{Name: "home-assistant"}, nil)
	ha.AddTool(&mcp.Tool{Name: "HassTurnOff", InputSchema: map[string]any{"type": "object"}},
		func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			w.haCalls = append(w.haCalls, req.Params.Name+" "+string(req.Params.Arguments))
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: `{"success":true}`}}}, nil
		})
	w.ha = ha
	haMCP := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return ha }, nil)
	w.srv = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ha/api/mcp/assist":
			body, _ := io.ReadAll(r.Body)
			if w.mcpFail != "" && bytes.Contains(body, []byte(`"`+w.mcpFail+`"`)) {
				http.Error(rw, "boom", http.StatusInternalServerError)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			haMCP.ServeHTTP(rw, r)
		case "/fast/v1/chat/completions":
			var req struct {
				Stream   bool
				Tools    []any
				Messages []struct{ Role, Content string }
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Messages[0].Role == "system" {
				w.fastSystem = req.Messages[0].Content
			}
			if !req.Stream {
				w.fastCalls = append(w.fastCalls, fmt.Sprintf("tools %d", len(req.Tools)))
				_, _ = rw.Write([]byte(w.fastReply))
				return
			}
			w.fastCalls = append(w.fastCalls, req.Messages[len(req.Messages)-1].Content)
			w.fastSecondTools = len(req.Tools)
			if w.fastSecond != "" {
				_, _ = rw.Write([]byte(w.fastSecond))
				return
			}
			_, _ = rw.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"The lamp is off.\"}}]}\n\ndata: [DONE]\n\n"))
		case "/llm/v1/models":
			if w.llmContext == 0 {
				http.NotFound(rw, r)
				return
			}
			_, _ = fmt.Fprintf(rw, `{"data":[{"id":"qwen","max_model_len":%d}]}`, w.llmContext)
		case "/ha/api/conversation/process":
			var req struct{ Language, Text string }
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.haLanguage = req.Language
			w.haTexts = append(w.haTexts, req.Text)
			_, _ = rw.Write([]byte(cmp.Or(w.haReplies[req.Text], w.haAnswer)))
		case "/audio/v1/audio/transcriptions":
			_, _ = fmt.Fprintf(rw, `{"text":%q}`, cmp.Or(w.heard, "Turn on the kitchen light"))
		case "/audio/v1/audio/speech":
			_, _ = rw.Write(make([]byte, 4800))
		case "/meteo/v1/forecast":
			w.meteoCalls++
			if w.meteoStatus != 0 {
				rw.WriteHeader(w.meteoStatus)
				return
			}
			_, _ = rw.Write([]byte(`{"current":{"temperature_2m":3,"weather_code":3},"daily":{"time":["2026-12-21","2026-12-22"],
				"weather_code":[3,61],"temperature_2m_max":[5,6],"temperature_2m_min":[1,2],"precipitation_probability_max":[10,80],"precipitation_sum":[0,6.2]}}`))
		case "/searx/search":
			time.Sleep(w.searxDelay)
			if w.searxStatus != 0 {
				rw.WriteHeader(w.searxStatus)
				return
			}
			_, _ = rw.Write([]byte(`{"results":[{"title":"Race report","url":"https://f1.example/r","content":"Norris won the 2026 title."}]}`))
		case "/llm/v1/chat/completions":
			var req struct {
				Kwargs   map[string]any `json:"chat_template_kwargs"`
				Tools    []any
				Messages []struct {
					Role, Content string
					Calls         []struct {
						Function struct{ Name, Arguments string }
					} `json:"tool_calls"`
				}
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Tools != nil {
				w.llmPast = nil
				for _, m := range req.Messages {
					for _, c := range m.Calls {
						w.llmPast = append(w.llmPast, c.Function.Name+" "+c.Function.Arguments)
					}
					if m.Role == "tool" {
						w.llmPast = append(w.llmPast, "result "+m.Content)
					}
				}
			}
			if req.Messages[0].Role == "system" {
				w.llmSystem = req.Messages[0].Content
			}
			w.llmThinks = append(w.llmThinks, req.Kwargs["enable_thinking"] != false)
			w.llmMsgs = nil
			for _, m := range req.Messages {
				w.llmMsgs = append(w.llmMsgs, llmMsg{m.Role, m.Content})
			}
			// The request text: from the user's sentence on, with the tool results of this turn.
			i := len(req.Messages) - 1
			for i > 0 && req.Messages[i].Role != "user" {
				i--
			}
			text, step := "", 0
			for _, m := range req.Messages[i:] {
				text += m.Content
				if m.Calls != nil {
					step++
				}
			}
			w.llmRequests = append(w.llmRequests, fmt.Sprintf("tools %d: %s", len(req.Tools), text))
			if req.Tools != nil && w.llmRejects {
				http.Error(rw, `{"error":{"message":"tools not supported"}}`, http.StatusBadRequest)
				return
			}
			if req.Tools != nil && step < len(w.llmSteps) {
				_, _ = rw.Write([]byte(`data: {"choices":[{"delta":{"tool_calls":[` + w.llmSteps[step] + `]}}]}` + "\n\ndata: [DONE]\n\n"))
				return
			}
			if req.Tools != nil && step == 0 && (w.llmSearch != "" || w.llmMemory != "" || w.llmRecall != "" || w.llmWeather || w.llmTodo != "" || w.llmQuiz != "" || w.llmHome != "" || w.llmCommand != "") {
				var calls []string
				if w.llmSearch != "" {
					calls = append(calls, `{"index":0,"function":{"name":"web_search","arguments":`+strconv.Quote(`{"query":"`+w.llmSearch+`"}`)+`}}`)
				}
				if w.llmMemory != "" {
					calls = append(calls, `{"index":1,"function":{"name":"memory","arguments":`+strconv.Quote(w.llmMemory)+`}}`)
				}
				if w.llmRecall != "" {
					calls = append(calls, `{"index":2,"function":{"name":"session_search","arguments":`+strconv.Quote(`{"query":"`+w.llmRecall+`"}`)+`}}`)
				}
				if name, args, ok := strings.Cut(w.llmQuiz, " "); ok {
					calls = append(calls, `{"index":5,"function":{"name":"`+name+`","arguments":`+strconv.Quote(args)+`}}`)
				}
				if w.llmTodo != "" {
					calls = append(calls, `{"index":4,"function":{"name":"todo_list","arguments":`+strconv.Quote(w.llmTodo)+`}}`)
				}
				if w.llmCommand != "" {
					calls = append(calls, `{"index":7,"function":{"name":"home_assistant","arguments":`+strconv.Quote(`{"request":"`+w.llmCommand+`"}`)+`}}`)
				}
				if w.llmHome != "" {
					calls = append(calls, `{"index":6,"function":{"name":"home_state","arguments":`+strconv.Quote(w.llmHome)+`}}`)
				}
				if w.llmWeather {
					calls = append(calls, `{"index":3,"function":{"name":"weather","arguments":"{}"}}`)
				}
				if w.llmToolText != "" {
					_, _ = rw.Write([]byte(`data: {"choices":[{"delta":{"content":` + strconv.Quote(w.llmToolText) + `}}]}` + "\n\n"))
				}
				_, _ = rw.Write([]byte(`data: {"choices":[{"delta":{"tool_calls":[` + strings.Join(calls, ",") + `]}}]}` + "\n\ndata: [DONE]\n\n"))
				return
			}
			w.llmCalls++
			_, _ = rw.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"From the model.\"}}]}\n\ndata: [DONE]\n\n"))
		default:
			http.NotFound(rw, r)
		}
	}))
	t.Cleanup(w.srv.Close)
	old := weather.ForecastURL
	weather.ForecastURL = w.srv.URL + "/meteo"
	t.Cleanup(func() { weather.ForecastURL = old })
	return w
}

func (w *world) load(t *testing.T, s settings.Settings, haURL string) (*Models, error) {
	t.Helper()
	return Load(context.Background(), fakeSettings{s: s, ha: settings.HAConnection{URL: haURL, Token: "tok"}, search: w.search}, fakeProviders{
		"prov_audio": provider.NewConn(provider.OpenAI, w.srv.URL+"/audio", ""),
		"prov_llm":   provider.NewConn(provider.OpenAI, w.srv.URL+"/llm", ""),
		"prov_fast":  provider.NewConn(provider.OpenAI, w.srv.URL+"/fast", ""),
	}, w.mem, w.conv, nil, w.quiz, testDevice)
}

func runTurn(t *testing.T, m *Models) (*sink, time.Duration, error) {
	t.Helper()
	s := &sink{}
	start := time.Now()
	rec, err := turn.Run(context.Background(), m, s, make([]byte, 3200), audio.Format{Rate: 16000, Width: 2, Channels: 1})
	s.path = rec.Path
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
	if s.text.String() != "Turned on the kitchen light." || w.llmCalls != 0 || s.path != turn.PathHomeAssistant {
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
			if err != nil || s.text.String() != "From the model." || w.llmCalls != 1 || s.path != turn.PathFullModel {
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
	if nc, ok := errors.AsType[*turn.NotConfiguredError](err); !ok || nc.Job != "full model" || s.errCode != "not_configured" || s.path != "" {
		t.Fatalf("not handled: err %v, device error %q", err, s.errCode)
	}
}

// T16: a set language reaches Home Assistant's intents; without one HA gets English.
func TestHomeAssistantLanguage(t *testing.T) {
	for lang, want := range map[string]string{"de": "de", "": "en"} {
		w := newWorld(t, haDone)
		st := complete()
		if lang != "" {
			st.Language = &lang
		}
		m, err := w.load(t, st, w.srv.URL+"/ha")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := runTurn(t, m); err != nil || w.haLanguage != want {
			t.Errorf("language %q: HA got %q (%v), want %q", lang, w.haLanguage, err, want)
		}
	}
}
