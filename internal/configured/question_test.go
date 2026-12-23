package configured

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/platteXDlol/alfred-server/internal/turn"
)

func TestIsQuestion(t *testing.T) {
	for text, want := range map[string]bool{
		"What is on at the cinema?":            true,
		"what's the weather like":              true, // speech to text without punctuation
		"Is the light on in the bedroom?":      true,
		"Alfred, how warm is it?":              true,
		"Hey Alfred, and who was Napoleon?":    true,
		"Wie ist das Wetter?":                  true,
		"Ist das Licht an?":                    true,
		"Can you turn off the light?":          false, // a command
		"Could you please dim the lights?":     false,
		"Kannst du das Licht ausmachen?":       false,
		"Turn on the light":                    false,
		"When I say good night, turn all off.": false, // a statement
		"What about turning off the lights?":   false,
		"Why don't you turn on the lights?":    false,
		"Island lights on":                     false, // only whole words
		"Alfred":                               false,
		"":                                     false,
	} {
		if got := isQuestion(text, "Alfred"); got != want {
			t.Errorf("isQuestion(%q) = %v, want %v", text, got, want)
		}
	}
}

// T36: for "What is on at the cinema?" the small model chose HA's "resume playback". A question
// never reaches it, so it cannot change anything at home.
func TestQuestionSkipsFastModel(t *testing.T) {
	w, m := fastSetup(t, fastTurnOff, true)
	w.heard = "What is on at the cinema?"
	s, _, err := runTurn(t, m)
	if err != nil || s.path != turn.PathFullModel || s.text.String() != "From the model." {
		t.Fatalf("err %v, path %s, text %q", err, s.path, s.text.String())
	}
	if len(w.fastCalls) != 0 || len(w.haCalls) != 0 {
		t.Fatalf("fast calls %q, HA calls %q; want none", w.fastCalls, w.haCalls)
	}
	if w.haLanguage == "" {
		t.Error("Home Assistant's own commands were not asked first")
	}
	// A polite command still goes the fast way.
	w, m = fastSetup(t, fastTurnOff, false)
	w.heard = "Can you turn off the lamp?"
	if s, _, err := runTurn(t, m); err != nil || s.path != turn.PathFastModel || len(w.haCalls) != 1 {
		t.Fatalf("command: err %v, path %s, HA calls %q", err, s.path, w.haCalls)
	}
}

// Without a full model the fast model is the only one that can answer.
func TestQuestionWithoutFullModel(t *testing.T) {
	w := newWorld(t, haNoHit)
	w.fastReply, w.heard = fastText, "How are you?"
	s := complete()
	s.Models.FullModel = nil
	s.Models.FastModel = ref("prov_fast", "small", "")
	s.Models.FastModelAnswers = true
	m, err := w.load(t, s, w.srv.URL+"/ha")
	if err != nil {
		t.Fatal(err)
	}
	if s, _, err := runTurn(t, m); err != nil || s.path != turn.PathFastModel || s.text.String() != "You're welcome." {
		t.Fatalf("err %v, path %s, text %q", err, s.path, s.text.String())
	}
}

// home_state lets the full model answer "Is the light on?" by reading HA; it can only read.
func TestHomeState(t *testing.T) {
	const args = `{"area":"bedroom","domain":"light"}`
	for name, tc := range map[string]struct {
		tool, result string // HA's tool ("" = not offered) and its answer
		isError      bool
		args, want   string // arguments HA gets and text for the answer
	}{
		"found":         {"homeassistant__GetLiveContext", "bedroom lamp: on", false, args, "bedroom lamp: on"},
		"older HA name": {"GetLiveContext", "bedroom lamp: on", false, args, "bedroom lamp: on"},
		"nothing found": {"homeassistant__GetLiveContext", `{"error": "No exposed entities found"}`, true, args, "shows no such device"},
		"no such tool":  {"", "", false, "", "cannot show the state"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, haNoHit)
			w.heard, w.llmHome = "Is the light on in the bedroom?", args
			got := ""
			if tc.tool != "" {
				w.ha.AddTool(&mcp.Tool{Name: tc.tool, InputSchema: map[string]any{"type": "object"}},
					func(_ context.Context, r *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
						got = string(r.Params.Arguments)
						return &mcp.CallToolResult{IsError: tc.isError, Content: []mcp.Content{&mcp.TextContent{Text: tc.result}}}, nil
					})
			}
			m, err := w.load(t, complete(), w.srv.URL+"/ha")
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := runTurn(t, m); err != nil {
				t.Fatal(err)
			}
			if got != tc.args {
				t.Errorf("HA got %q, want %q", got, tc.args)
			}
			if len(w.llmRequests) != 2 || !strings.Contains(w.llmRequests[1], tc.want) {
				t.Fatalf("requests %q, want %q", w.llmRequests, tc.want)
			}
			// Names and media titles come from outside: they stay out of requests with tools.
			w.llmHome = ""
			if past := pastTools(t, w); !strings.Contains(past, "home_state {") || strings.Contains(past, "lamp: on") {
				t.Errorf("history = %s", past)
			}
		})
	}
	// Not offered without Home Assistant.
	w := newWorld(t, haNoHit)
	if _, _, err := runTurn(t, load(t, w)); err != nil || !strings.HasPrefix(w.llmRequests[0], "tools 5: ") {
		t.Fatalf("without HA: err %v, requests %q", err, w.llmRequests)
	}
}
