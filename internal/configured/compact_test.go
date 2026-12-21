package configured

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/platteXDlol/alfred-server/internal/conversations"
	"github.com/platteXDlol/alfred-server/internal/llm"
)

func exchanges(n int, question, answer string) []conversations.Exchange {
	es := make([]conversations.Exchange, n)
	for i := range es {
		es[i] = conversations.Exchange{At: time.Now(), User: fmt.Sprintf("question %d %s", i, question), Answer: answer}
	}
	return es
}

func size(msgs []llm.Message) (n int) {
	for _, m := range msgs {
		n += len(m.Content)
	}
	return n
}

// A short conversation stays word for word, without a summary.
func TestCompactShortConversation(t *testing.T) {
	tail, earlier := compact(exchanges(3, "short", "Fine."), "", 8192)
	if len(tail) != 6 || earlier != "" {
		t.Fatalf("tail %d messages, earlier %q", len(tail), earlier)
	}
}

// Older exchanges become "You: … / Alfred: <first sentence>" lines; the newest stay
// verbatim within a quarter of the context; together within half of it.
func TestCompactOlderExchanges(t *testing.T) {
	long := strings.Repeat("ä", 400) // 400 runes, 800 bytes: cut by characters, not bytes
	es := exchanges(10, long, "Norris won the title. He drove brilliantly all season.")
	es[2].Sources = []conversations.Source{{Title: "Race report", URL: "https://f1.example/r"}}
	system := strings.Repeat("s", 200)
	tail, earlier := compact(es, system, 4096) // half = 8192 characters, a quarter = 4096

	if size(tail) > 4096 || len(tail) < 2 || !strings.HasPrefix(tail[len(tail)-2].Content, "question 9 ") {
		t.Fatalf("tail: %d messages, %d characters", len(tail), size(tail))
	}
	if total := len(system) + size(tail) + len(earlier); total > 8192 {
		t.Fatalf("system + tail + summary = %d characters, want ≤ 8192", total)
	}
	for _, want := range []string{"Earlier in this conversation", "You: question 0 ", "…", "Alfred: Norris won the title.", "(Sources: Race report)"} {
		if !strings.Contains(earlier, want) {
			t.Errorf("summary lacks %q:\n%s", want, earlier)
		}
	}
	for _, bad := range []string{"brilliantly", "https://", strings.Repeat("ä", 301)} {
		if strings.Contains(earlier, bad) {
			t.Errorf("summary contains %q", bad)
		}
	}
	if strings.Contains(earlier, "question 9 ") {
		t.Error("the verbatim tail is also in the summary")
	}
}

// When even the summary is too big, the oldest lines go and a marker says how many.
func TestCompactOmitsOldestLines(t *testing.T) {
	es := exchanges(200, "about the weather", "It will rain.")
	tail, earlier := compact(es, "", 4096)
	if !strings.Contains(earlier, "earlier exchanges omitted") || strings.Contains(earlier, "You: question 0 ") ||
		!strings.Contains(earlier, "session_search") {
		t.Fatalf("summary:\n%s", earlier)
	}
	if last := fmt.Sprintf("You: question %d ", 200-len(tail)/2-1); !strings.Contains(earlier, last) { // the newest summarized one stays
		t.Fatalf("newest summary lines missing:\n%s", earlier)
	}
}

// The last exchange stays verbatim even above a quarter, as long as it fits the half.
func TestCompactKeepsLastExchange(t *testing.T) {
	es := exchanges(2, "q", strings.Repeat("Long answer. ", 400)) // ~5200 characters
	tail, _ := compact(es, "", 4096)
	if len(tail) != 2 || !strings.HasPrefix(tail[0].Content, "question 1 ") {
		t.Fatalf("tail = %d messages", len(tail))
	}
}
