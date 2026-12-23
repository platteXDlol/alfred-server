package llm

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/platteXDlol/alfred-server/internal/provider"
)

// T32: tools used in earlier turns go into the history in each provider's own format.
func TestPastToolsInHistory(t *testing.T) {
	history := []Message{
		{Role: "user", Content: "Put milk on the list"},
		{Role: "assistant", Content: "Done.", Used: []ToolUse{
			{Name: "todo_list", Args: `{"action":"add"}`, Result: "added"},
			{Name: "weather", Args: `broken`, Result: "sunny"}, // never send broken JSON
		}},
		{Role: "user", Content: "And eggs"},
	}
	plain := `[{"content":"Put milk on the list","role":"user"},{"content":"Done.","role":"assistant"},{"content":"And eggs","role":"user"}]`
	for _, tc := range []struct {
		name  string
		kind  provider.Kind
		path  string
		end   string
		tools []Tool
		want  string
	}{
		{"openai", provider.OpenAI, "/v1/chat/completions", `data: [DONE]`, []Tool{webSearch},
			`[{"content":"Put milk on the list","role":"user"},` +
				`{"content":null,"role":"assistant","tool_calls":[{"function":{"arguments":"{\"action\":\"add\"}","name":"todo_list"},"id":"call_1_0","type":"function"},` +
				`{"function":{"arguments":"{}","name":"weather"},"id":"call_1_1","type":"function"}]},` +
				`{"content":"added","role":"tool","tool_call_id":"call_1_0"},{"content":"sunny","role":"tool","tool_call_id":"call_1_1"},` +
				`{"content":"Done.","role":"assistant"},{"content":"And eggs","role":"user"}]`},
		{"anthropic", provider.Anthropic, "/v1/messages", `data: {"type":"message_stop"}`, []Tool{webSearch},
			`[{"content":"Put milk on the list","role":"user"},` +
				`{"content":[{"id":"call_1_0","input":{"action":"add"},"name":"todo_list","type":"tool_use"},{"id":"call_1_1","input":{},"name":"weather","type":"tool_use"}],"role":"assistant"},` +
				`{"content":[{"content":"added","tool_use_id":"call_1_0","type":"tool_result"},{"content":"sunny","tool_use_id":"call_1_1","type":"tool_result"}],"role":"user"},` +
				`{"content":"Done.","role":"assistant"},{"content":"And eggs","role":"user"}]`},
		// Without tools in the request, providers may reject tool calls in the history.
		{"openai without tools", provider.OpenAI, "/v1/chat/completions", `data: [DONE]`, nil, plain},
		{"anthropic without tools", provider.Anthropic, "/v1/messages", `data: {"type":"message_stop"}`, nil, plain},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, req := sse(t, tc.path, tc.end)
			if _, err := StreamTools(context.Background(), provider.NewConn(tc.kind, srv.URL, ""), "m1", "", history, tc.tools, func(string) error { return nil }); err != nil {
				t.Fatal(err)
			}
			if got, _ := json.Marshal((*req)["messages"]); string(got) != tc.want {
				t.Errorf("messages = %s\nwant       %s", got, tc.want)
			}
		})
	}
}
