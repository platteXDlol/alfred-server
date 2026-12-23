package configured

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/platteXDlol/alfred-server/internal/settings"
)

func call(name, args string) string {
	return fmt.Sprintf(`{"index":0,"function":{"name":%q,"arguments":%q}}`, name, args)
}

// loopTurn runs one turn in which the full model makes the tool calls step by step.
func loopTurn(t *testing.T, w *world, steps ...string) *sink {
	t.Helper()
	w.llmSteps, w.llmRequests = steps, nil
	m, err := w.load(t, complete(), w.srv.URL+"/ha")
	if err != nil {
		t.Fatal(err)
	}
	s, _, err := runTurn(t, m)
	if err != nil || s.text.String() != "From the model." {
		t.Fatalf("err %v, text %q", err, s.text.String())
	}
	return s
}

// T44: "Separate, not in one" needs three steps: read the list, remove the entry, add both. With
// one step the model read the list and then claimed the rest.
func TestSeveralToolSteps(t *testing.T) {
	w := newWorld(t, haNoHit)
	addTodoTools(w, "todo__", "Shopping list")
	loopTurn(t, w,
		call("todo_list", `{"action":"read"}`),
		call("todo_list", `{"action":"remove","items":["eggs and butter"]}`),
		call("todo_list", `{"action":"add","items":["eggs","butter"]}`))
	var did []string
	for _, c := range w.haCalls {
		did = append(did, strings.Fields(c)[0])
	}
	if want := []string{"todo__get_items", "todo__HassListRemoveItem", "todo__HassListAddItem", "todo__HassListAddItem"}; !slices.Equal(did, want) {
		t.Fatalf("HA calls = %q, want %q", did, want)
	}
	if len(w.llmRequests) != 4 || !strings.Contains(w.llmRequests[1], "Milk") {
		t.Errorf("requests = %q; want 4, each with the results so far", w.llmRequests)
	}
	// The next turn knows all steps.
	w.llmSteps = nil
	if past := pastTools(t, w); strings.Count(past, "todo_list {") != 3 {
		t.Errorf("history = %s", past)
	}
}

// Text from outside ends the tool steps: nothing in it can act. A quiz waits for the user's answer.
func TestToolStepsEnd(t *testing.T) {
	add := call("todo_list", `{"action":"add","items":["eggs"]}`)
	for name, first := range map[string]string{
		"web search":     call("web_search", `{"query":"F1"}`),
		"session search": call("session_search", `{"query":"F1"}`),
		"home state":     call("home_state", `{}`),
		"quiz":           call("quiz_start", `{"deck":"Spanish"}`),
		"mixed":          call("weather", `{}`) + "," + strings.Replace(call("web_search", `{"query":"F1"}`), `"index":0`, `"index":1`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, haNoHit)
			w.search = settings.SearchConnection{Kind: "searxng", URL: w.srv.URL + "/searx"}
			addTodoTools(w, "todo__", "Shopping list")
			quizDeck(t, w)
			w.llmSteps = []string{first, add}
			m, err := w.load(t, complete(), w.srv.URL+"/ha")
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := runTurn(t, m); err != nil {
				t.Fatal(err)
			}
			if len(w.llmRequests) != 2 || !strings.HasPrefix(w.llmRequests[1], "tools 0: ") || len(w.haCalls) != 0 {
				t.Errorf("requests = %q, HA calls %q; want an answer without tools", w.llmRequests, w.haCalls)
			}
		})
	}
}

// A model that never stops gets a last request without tools, and no command runs twice.
func TestToolStepsAreLimited(t *testing.T) {
	w := newWorld(t, haNoHit)
	addTodoTools(w, "todo__", "Shopping list")
	add := call("todo_list", `{"action":"add","items":["eggs"]}`)
	loopTurn(t, w, add, add, add, add, add, add, add, add)
	if len(w.haCalls) != 1 {
		t.Errorf("HA calls = %q, want one", w.haCalls)
	}
	if n := len(w.llmRequests); n != maxToolSteps+1 || !strings.HasPrefix(w.llmRequests[n-1], "tools 0: ") {
		t.Errorf("%d requests, last %q", n, w.llmRequests[n-1])
	}
	// Reading again after a change is not a repetition.
	w = newWorld(t, haNoHit)
	addTodoTools(w, "todo__", "Shopping list")
	read := call("todo_list", `{"action":"read"}`)
	loopTurn(t, w, read, add, read)
	if len(w.haCalls) != 3 {
		t.Errorf("HA calls = %q, want read, add, read", w.haCalls)
	}
}
