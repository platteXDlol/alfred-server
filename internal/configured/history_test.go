package configured

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/platteXDlol/alfred-server/internal/conversations"
	"github.com/platteXDlol/alfred-server/internal/turn"
)

func addExchange(t *testing.T, w *world, ago time.Duration, user, answer string, sources ...conversations.Source) {
	t.Helper()
	e := conversations.Exchange{At: time.Now().Add(-ago), Path: turn.PathFullModel, User: user, Answer: answer, Sources: sources}
	if err := w.conv.Add(context.Background(), testDevice, 15*time.Minute, e); err != nil {
		t.Fatal(err)
	}
}

func current(t *testing.T, w *world) []conversations.Exchange {
	t.Helper()
	es, err := w.conv.Current(context.Background(), testDevice, time.Now(), 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	return es
}

// The full model sees the earlier exchanges of the conversation, sources included,
// so "what were your sources?" can be answered; the current question comes last.
func TestHistoryInFullModelRequest(t *testing.T) {
	w := newWorld(t, haNoHit)
	addExchange(t, w, 3*time.Minute, "Who won F1 in 2026?", "Lando Norris, Master.", conversations.Source{Title: "Race report", URL: "https://f1.example/r"})
	addExchange(t, w, 2*time.Minute, "Lights on", "Turned on the lights.")
	if _, _, err := runTurn(t, load(t, w)); err != nil {
		t.Fatal(err)
	}
	got := w.llmMsgs[1:] // after the system prompt
	want := []llmMsg{
		{"user", "Who won F1 in 2026?"},
		{"assistant", "Lando Norris, Master.\n(Sources: Race report – https://f1.example/r)"},
		{"user", "Lights on"},
		{"assistant", "Turned on the lights."},
		{"user", "Turn on the kitchen light"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("messages =\n%q\nwant\n%q", got, want)
	}
}

// A conversation ends after the idle window: older exchanges are not sent.
func TestHistoryEndsAfterIdle(t *testing.T) {
	w := newWorld(t, haNoHit)
	addExchange(t, w, 20*time.Minute, "Old topic", "Old answer.")
	if _, _, err := runTurn(t, load(t, w)); err != nil {
		t.Fatal(err)
	}
	if len(w.llmMsgs) != 2 {
		t.Fatalf("messages = %q, want system + question", w.llmMsgs)
	}
}

// Every answered turn is stored, whichever path answered it.
func TestExchangeStoredForEveryPath(t *testing.T) {
	w := newWorld(t, haNoHit)
	if _, _, err := runTurn(t, load(t, w)); err != nil {
		t.Fatal(err)
	}
	w.haAnswer = haDone
	m, err := w.load(t, complete(), w.srv.URL+"/ha")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := runTurn(t, m); err != nil {
		t.Fatal(err)
	}
	es := current(t, w)
	if len(es) != 2 || es[0].Path != turn.PathFullModel || es[0].User != "Turn on the kitchen light" || es[0].Answer != "From the model." ||
		es[1].Path != turn.PathHomeAssistant || es[1].Answer != "Turned on the kitchen light." {
		t.Fatalf("stored = %+v", es)
	}
}

// A searched answer is stored with its sources (and the filler that was spoken).
func TestSourcesStored(t *testing.T) {
	w := searchSetup(t)
	if _, _, err := runTurn(t, load(t, w)); err != nil {
		t.Fatal(err)
	}
	es := current(t, w)
	if len(es) != 1 || !strings.HasSuffix(es[0].Answer, "From the model.") ||
		!reflect.DeepEqual(es[0].Sources, []conversations.Source{{Title: "Race report", URL: "https://f1.example/r"}}) {
		t.Fatalf("stored = %+v", es)
	}
}

// Prompt + memory + history stay within half the context: the newest exchanges verbatim,
// the older ones compacted into the system prompt (nothing is silently lost).
func TestHistoryCompactsOlder(t *testing.T) {
	w := newWorld(t, haNoHit)
	long := strings.Repeat("word ", 200) // 1000 characters ≈ 250 tokens
	for i := range 10 {
		addExchange(t, w, time.Duration(10-i)*time.Minute, fmt.Sprintf("question %d %s", i, long), "answer")
	}
	st := complete()
	st.Models.FullModel.ContextTokens = 4096 // budget 2048 tokens ≈ 8192 characters
	m, err := w.load(t, st, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := runTurn(t, m); err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, msg := range w.llmMsgs[:len(w.llmMsgs)-1] { // the current question is not history
		total += len(msg.Content)
	}
	if total > 2048*4 {
		t.Fatalf("%d characters of prompt and history", total)
	}
	if !strings.HasPrefix(w.llmMsgs[len(w.llmMsgs)-3].Content, "question 9 ") || !strings.Contains(w.llmSystem, "You: question 0 ") {
		t.Fatalf("newest verbatim, oldest compacted; system:\n%s", w.llmSystem)
	}
}

// The context size: an override wins, else the provider's, else 8192.
func TestContextSize(t *testing.T) {
	w := newWorld(t, haNoHit)
	if m := load(t, w); m.contextTokens != 8192 {
		t.Errorf("nothing detected: %d", m.contextTokens)
	}
	w2 := newWorld(t, haNoHit)
	w2.llmContext = 32768
	if m := load(t, w2); m.contextTokens != 32768 {
		t.Errorf("detected: %d", m.contextTokens)
	}
	st := complete()
	st.Models.FullModel.ContextTokens = 4096
	if m, err := w2.load(t, st, ""); err != nil || m.contextTokens != 4096 {
		t.Errorf("override: %d (%v)", m.contextTokens, err)
	}
}
