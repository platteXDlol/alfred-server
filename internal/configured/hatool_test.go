package configured

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/platteXDlol/alfred-server/internal/turn"
)

// T37: after "Added milk" from Home Assistant, "And eggs" is not a sentence HA understands. The
// full model needs a real tool for it; without one it only claimed "Added eggs".
func TestFullModelCommandsHomeAssistant(t *testing.T) {
	for name, tc := range map[string]struct {
		reply      string
		want, past string // in the answer request; in the history of the next turn
	}{
		"done":           {haDone, "Done.", "Done. The answer contains the result."},
		"question":       {strings.Replace(haDone, "action_done", "query_answer", 1), "Turned on the kitchen light.", "Done. The answer contains the result."},
		"not understood": {haNoHit, "nothing was done", "nothing was done"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, haNoHit)
			w.heard, w.llmCommand = "And eggs", "Add eggs to the shopping list"
			w.haReplies = map[string]string{"Add eggs to the shopping list": tc.reply}
			m, err := w.load(t, complete(), w.srv.URL+"/ha")
			if err != nil {
				t.Fatal(err)
			}
			if s, _, err := runTurn(t, m); err != nil || s.path != turn.PathFullModel {
				t.Fatalf("path %s, err %v", s.path, err)
			}
			if want := []string{"And eggs", "Add eggs to the shopping list"}; !slices.Equal(w.haTexts, want) {
				t.Errorf("HA heard %q, want %q", w.haTexts, want)
			}
			if len(w.llmRequests) != 2 || strings.HasPrefix(w.llmRequests[1], "tools 0: ") != (name == "question") || !strings.Contains(w.llmRequests[1], tc.want) {
				t.Fatalf("requests = %q, want %q", w.llmRequests, tc.want)
			}
			w.llmCommand = ""
			if past := pastTools(t, w); !strings.Contains(past, "home_assistant {") || !strings.Contains(past, tc.past) || strings.Contains(past, "Turned on") {
				t.Errorf("history = %s", past)
			}
		})
	}
}

// During a quiz an answer like "light" must not switch anything, and without HA there is no tool.
func TestHomeAssistantToolOffered(t *testing.T) {
	w := newWorld(t, haNoHit)
	quizDeck(t, w)
	offered := func(url string) string {
		w.llmRequests = nil
		m, err := w.load(t, complete(), url)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := runTurn(t, m); err != nil {
			t.Fatal(err)
		}
		return w.llmRequests[0][:len("tools 0")]
	}
	if got := offered(""); got != "tools 5" {
		t.Errorf("without HA: %s", got)
	}
	if got := offered(w.srv.URL + "/ha"); got != "tools 7" { // + home_state, home_assistant
		t.Errorf("with HA: %s", got)
	}
	if _, err := w.quiz.Start(t.Context(), testDevice, "Spanish", time.Hour); err != nil {
		t.Fatal(err)
	}
	if got := offered(w.srv.URL + "/ha"); got != "tools 8" { // + home_state, quiz_grade, quiz_stop
		t.Errorf("during a quiz: %s", got)
	}
}

// T37: the fast model does not know the conversation: it made "I have added milk" out of "And
// eggs". It only gets the first sentence of a conversation.
func TestFastModelOnlyStartsConversations(t *testing.T) {
	w, m := fastSetup(t, fastTurnOff, false)
	if s, _, err := runTurn(t, m); err != nil || s.path != turn.PathFastModel {
		t.Fatalf("first turn: path %s, err %v", s.path, err)
	}
	s := complete()
	s.Models.FastModel = ref("prov_fast", "small", "")
	w.heard, w.fastCalls = "And the bedroom too", nil
	m, err := w.load(t, s, w.srv.URL+"/ha")
	if err != nil {
		t.Fatal(err)
	}
	if s, _, err := runTurn(t, m); err != nil || s.path != turn.PathFullModel || len(w.fastCalls) != 0 {
		t.Fatalf("follow-up: path %s, fast calls %q, err %v", s.path, w.fastCalls, err)
	}
}
