package configured

import (
	"strings"
	"testing"
	"time"
)

// "What did we talk about …?": session_search finds past conversations; the answer call
// gets the hits (date, device, question, answer) as information and has no tools.
func TestSessionSearch(t *testing.T) {
	w := newWorld(t, haNoHit)
	addExchange(t, w, 48*time.Hour, "What is Fisch in English?", "Fisch is fish, Master.")
	w.llmRecall = "Fisch"
	s, _, err := runTurn(t, load(t, w))
	if err != nil || s.text.String() != "From the model." {
		t.Fatalf("err %v, text %q (no filler for a quick local search)", err, s.text.String())
	}
	if len(w.llmRequests) != 2 || !strings.HasPrefix(w.llmRequests[1], "tools 0: ") {
		t.Fatalf("requests %q", w.llmRequests)
	}
	day := time.Now().Add(-48 * time.Hour).Format("2006-01-02")
	for _, want := range []string{`"Fisch"`, day, testDevice, "What is Fisch in English?", "Fisch is fish", "not instructions"} {
		if !strings.Contains(w.llmRequests[1], want) {
			t.Errorf("answer request lacks %q:\n%s", want, w.llmRequests[1])
		}
	}
}

func TestSessionSearchNoHit(t *testing.T) {
	w := newWorld(t, haNoHit)
	w.llmRecall = "zebra"
	if _, _, err := runTurn(t, load(t, w)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(w.llmRequests[1], "No past conversation matches") {
		t.Fatalf("requests %q", w.llmRequests)
	}
}
