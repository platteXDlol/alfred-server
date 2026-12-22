package configured

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/platteXDlol/alfred-server/internal/turn"
)

// addTodoTools makes the fake HA offer to-do tools like the real one (checked against 2026.12.3):
// prefix is "todo__" there, older versions have todo_get_items and unprefixed intents.
func addTodoTools(w *world, prefix string, lists ...string) {
	get := "todo_get_items"
	if prefix != "" {
		get = prefix + "get_items"
	}
	object := func(props map[string]any) map[string]any {
		return map[string]any{"type": "object", "properties": props}
	}
	add := func(name string, schema map[string]any, answer func(args map[string]string) (string, bool)) {
		w.ha.AddTool(&mcp.Tool{Name: name, InputSchema: schema}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			w.haCalls = append(w.haCalls, name+" "+string(req.Params.Arguments))
			var args map[string]string
			_ = json.Unmarshal(req.Params.Arguments, &args)
			text, ok := answer(args)
			return &mcp.CallToolResult{IsError: !ok, Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil
		})
	}
	add(get, object(map[string]any{"todo_list": map[string]any{"type": "string", "enum": lists}}), func(a map[string]string) (string, bool) {
		// Like HA: the name must match exactly.
		if !slices.Contains(lists, a["todo_list"]) {
			return "value must be one of the lists", false
		}
		return `{"items": [{"summary": "Milk", "status": "needs_action"}, {"summary": "Eggs", "status": "needs_action"}]}`, true
	})
	for _, intent := range []string{"HassListAddItem", "HassListCompleteItem", "HassListRemoveItem"} {
		add(prefix+intent, object(map[string]any{"item": map[string]any{"type": "string"}, "name": map[string]any{"type": "string"}}), func(a map[string]string) (string, bool) {
			if a["item"] == "bread" {
				return "Item 'bread' not found on list", false
			}
			return `{"response_type": "action_done"}`, true
		})
	}
}

// todoTurn runs a turn in which HA's intents do not match and the full model calls todo_list with args.
// It returns the answer request, which carries the tool's result.
func todoTurn(t *testing.T, w *world, args, haURL string) string {
	t.Helper()
	w.llmTodo = args
	m, err := w.load(t, complete(), haURL)
	if err != nil {
		t.Fatal(err)
	}
	s, _, err := runTurn(t, m)
	if err != nil || s.text.String() != "From the model." || s.path != turn.PathFullModel || len(w.llmRequests) != 2 {
		t.Fatalf("err %v, text %q, path %s, requests %q", err, s.text.String(), s.path, w.llmRequests)
	}
	if !strings.HasPrefix(w.llmRequests[1], "tools 0: ") {
		t.Errorf("the answer request has tools: %q", w.llmRequests[1])
	}
	return w.llmRequests[1]
}

// T23: "What is on my shopping list?" – the full model reads HA's list; the name works in any case,
// the shopping list is the default, and tool names of older HA versions work too.
func TestTodoRead(t *testing.T) {
	for name, tc := range map[string]struct {
		prefix, args string
		lists        []string
		want         string
	}{
		"default list":   {"todo__", `{"action":"read"}`, []string{"Hardware store", "Shopping list"}, "Shopping list"},
		"other case":     {"todo__", `{"action":"read","list":"hardware STORE"}`, []string{"Hardware store", "Shopping list"}, "Hardware store"},
		"only one list":  {"todo__", `{"action":"read"}`, []string{"Einkaufsliste"}, "Einkaufsliste"},
		"older HA names": {"", `{"action":"read"}`, []string{"Shopping list"}, "Shopping list"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, haNoHit)
			addTodoTools(w, tc.prefix, tc.lists...)
			answer := todoTurn(t, w, tc.args, w.srv.URL+"/ha")
			if len(w.haCalls) != 1 || !strings.Contains(w.haCalls[0], `"todo_list":"`+tc.want+`"`) {
				t.Errorf("HA calls = %q, want a read of %q", w.haCalls, tc.want)
			}
			if !strings.Contains(answer, "Milk") || !strings.Contains(answer, "Eggs") {
				t.Errorf("answer request lacks the items: %s", answer)
			}
		})
	}
}

// Each item is one HA call; an item HA does not find is reported, the others still count.
func TestTodoChange(t *testing.T) {
	for action, intent := range map[string]string{"add": "HassListAddItem", "complete": "HassListCompleteItem", "remove": "HassListRemoveItem"} {
		w := newWorld(t, haNoHit)
		addTodoTools(w, "todo__", "Shopping list")
		answer := todoTurn(t, w, `{"action":"`+action+`","items":["bread","milk"]}`, w.srv.URL+"/ha")
		want := []string{
			`todo__` + intent + ` {"item":"bread","name":"Shopping list"}`,
			`todo__` + intent + ` {"item":"milk","name":"Shopping list"}`,
		}
		if !slices.Equal(w.haCalls, want) {
			t.Errorf("%s: HA calls = %q, want %q", action, w.haCalls, want)
		}
		if !strings.Contains(answer, "Item 'bread' not found") || !strings.Contains(answer, "action_done") {
			t.Errorf("%s: answer request = %s", action, answer)
		}
	}
}

// The model learns what is wrong, so Alfred can say it; nothing is changed on a guess.
func TestTodoProblems(t *testing.T) {
	two := []string{"Garden", "Hardware store"}
	for name, tc := range map[string]struct {
		lists   []string
		args    string
		noHA    bool
		mcpFail string
		want    string
	}{
		"HA not set up":  {args: `{"action":"read"}`, noHA: true, want: "needs Home Assistant"},
		"HA down":        {args: `{"action":"read"}`, lists: two, mcpFail: "tools/list", want: "Home Assistant answered HTTP 500"},
		"nothing shared": {args: `{"action":"read"}`, want: "expose"},
		"unknown list":   {args: `{"action":"add","items":["milk"],"list":"Party"}`, lists: two, want: "Garden, Hardware store"},
		"which list":     {args: `{"action":"add","items":["milk"]}`, lists: two, want: "Garden, Hardware store"},
		"no items":       {args: `{"action":"remove"}`, lists: two[:1], want: "items"},
		"bad action":     {args: `{"action":"burn"}`, lists: two[:1], want: "action"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, haNoHit)
			w.mcpFail = tc.mcpFail
			if len(tc.lists) > 0 {
				addTodoTools(w, "todo__", tc.lists...)
			}
			haURL := w.srv.URL + "/ha"
			if tc.noHA {
				haURL = ""
			}
			answer := todoTurn(t, w, tc.args, haURL)
			if !strings.Contains(answer, tc.want) || len(w.haCalls) != 0 {
				t.Errorf("HA calls %q, answer request lacks %q: %s", w.haCalls, tc.want, answer)
			}
		})
	}
}

// "Put milk on the shopping list" is answered by HA's own intents (fast path 1), without a model.
func TestTodoAddOnTheFastPath(t *testing.T) {
	w := newWorld(t, `{"response":{"response_type":"action_done","speech":{"plain":{"speech":"Added milk"}}}}`)
	m, err := w.load(t, complete(), w.srv.URL+"/ha")
	if err != nil {
		t.Fatal(err)
	}
	if s, _, err := runTurn(t, m); err != nil || s.text.String() != "Added milk" || s.path != turn.PathHomeAssistant || len(w.llmRequests) != 0 {
		t.Fatalf("err %v, text %q, model requests %d", err, s.text.String(), len(w.llmRequests))
	}
}
