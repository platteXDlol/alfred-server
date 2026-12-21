package configured

import (
	"strings"
	"testing"

	"github.com/platteXDlol/alfred-server/internal/turn"
)

const (
	fastTurnOff = `{"choices":[{"message":{"tool_calls":[{"function":{"name":"HassTurnOff","arguments":"{\"name\":\"lamp\"}"}}]}}]}`
	fastHandOff = `{"choices":[{"message":{"tool_calls":[{"function":{"name":"hand_to_full_model","arguments":"{}"}}]}}]}`
	fastText    = `{"choices":[{"message":{"content":"You're welcome."}}]}`
)

// fastSetup: HA set up but its intents do not match, so fast path 2 decides.
func fastSetup(t *testing.T, fastReply string, answers bool) (*world, *Models) {
	t.Helper()
	w := newWorld(t, haNoHit)
	w.fastReply = fastReply
	s := complete()
	s.Models.FastModel = ref("prov_fast", "small", "")
	s.Models.FastModelAnswers = answers
	m, err := w.load(t, s, w.srv.URL+"/ha")
	if err != nil {
		t.Fatal(err)
	}
	return w, m
}

// Given "can you turn off the lamp", the fast model acts through HA and a second
// fast-model call speaks the result; the full model is not called.
func TestFastModelActs(t *testing.T) {
	w, m := fastSetup(t, fastTurnOff, false)
	s, _, err := runTurn(t, m)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(w.haCalls, "|") != `HassTurnOff {"name":"lamp"}` {
		t.Errorf("HA calls = %q", w.haCalls)
	}
	if s.text.String() != "The lamp is off." || w.llmCalls != 0 || s.path != turn.PathFastModel {
		t.Errorf("text %q, full model calls %d", s.text.String(), w.llmCalls)
	}
	if len(w.fastCalls) != 2 || w.fastCalls[0] != "tools 2" {
		t.Fatalf("fast calls = %q; want the tool call (HassTurnOff + hand_to_full_model), then the reply", w.fastCalls)
	}
	if p := w.fastCalls[1]; !strings.Contains(p, "Turn on the kitchen light") || !strings.Contains(p, `{"success":true}`) {
		t.Errorf("second call prompt = %q; want the user's text and HA's result", p)
	}
}

func TestFastModelHandsOver(t *testing.T) {
	w, m := fastSetup(t, fastHandOff, true)
	if s, _, err := runTurn(t, m); err != nil || s.text.String() != "From the model." || w.haCalls != nil || s.path != turn.PathFullModel {
		t.Fatalf("err %v, text %q, HA calls %q", err, s.text.String(), w.haCalls)
	}
}

// fastModelAnswers decides what a plain-text reply does.
func TestFastModelPlainText(t *testing.T) {
	w, m := fastSetup(t, fastText, true)
	if s, _, err := runTurn(t, m); err != nil || s.text.String() != "You're welcome." || w.llmCalls != 0 || s.path != turn.PathFastModel {
		t.Fatalf("answers on: err %v, text %q, full model calls %d", err, s.text.String(), w.llmCalls)
	}
	w, m = fastSetup(t, fastText, false)
	if s, _, err := runTurn(t, m); err != nil || s.text.String() != "From the model." || w.llmCalls != 1 {
		t.Fatalf("answers off: err %v, text %q, full model calls %d", err, s.text.String(), w.llmCalls)
	}
}

// HA's tool list fails → questions still work through the full model.
// A tool call fails → it was a command: Alfred says HA is not reachable.
func TestFastModelWhenHomeAssistantFails(t *testing.T) {
	w, m := fastSetup(t, fastTurnOff, false)
	w.mcpFail = "tools/list"
	if s, _, err := runTurn(t, m); err != nil || s.text.String() != "From the model." || w.fastCalls != nil {
		t.Fatalf("list fails: err %v, text %q, fast calls %q", err, s.text.String(), w.fastCalls)
	}

	w, m = fastSetup(t, fastTurnOff, false)
	w.mcpFail = "tools/call"
	if s, _, err := runTurn(t, m); err != nil || s.text.String() != "Home Assistant is not reachable." || w.llmCalls != 0 || s.path != turn.PathFastModel {
		t.Fatalf("call fails: err %v, text %q, full model calls %d", err, s.text.String(), w.llmCalls)
	}
}

// The fast model fails (or is not set) → the full model answers.
func TestFastModelMissingOrFailing(t *testing.T) {
	w, m := fastSetup(t, `{"error":{"message":"model not loaded"}}`, false)
	if s, _, err := runTurn(t, m); err != nil || s.text.String() != "From the model." || len(w.fastCalls) != 1 {
		t.Fatalf("fast model error: err %v, text %q, fast calls %q", err, s.text.String(), w.fastCalls)
	}

	w = newWorld(t, haNoHit)
	m, err := w.load(t, complete(), w.srv.URL+"/ha") // no fast model
	if err != nil {
		t.Fatal(err)
	}
	if s, _, err := runTurn(t, m); err != nil || s.text.String() != "From the model." || w.fastCalls != nil {
		t.Fatalf("no fast model: err %v, text %q, fast calls %q", err, s.text.String(), w.fastCalls)
	}
}
