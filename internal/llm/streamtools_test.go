package llm

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/platteXDlol/alfred-server/internal/provider"
)

var webSearch = Tool{Name: "web_search", Description: "Search the web", Schema: []byte(`{"type":"object"}`)}

func streamTools(t *testing.T, c provider.Conn) (string, []ToolCall, error) {
	t.Helper()
	var out []string
	calls, err := StreamTools(context.Background(), c, "m1", "You are Alfred.", []Message{{Role: "user", Content: "Who won?"}}, []Tool{webSearch},
		func(d string) error { out = append(out, d); return nil })
	return strings.Join(out, "|"), calls, err
}

func TestOpenAIStreamToolCall(t *testing.T) {
	srv, req := sse(t, "/v1/chat/completions",
		`data: {"choices":[{"delta":{"content":"Let me check."}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"web_search","arguments":""}}]}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"query\":"}}]}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"F1 2026\"}"}}]}}]}`,
		`data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		`data: [DONE]`)
	text, calls, err := streamTools(t, provider.NewConn(provider.OpenAI, srv.URL, ""))
	if err != nil || text != "Let me check." || len(calls) != 1 || calls[0].Name != "web_search" || string(calls[0].Args) != `{"query":"F1 2026"}` {
		t.Fatalf("text %q, calls %s, err %v", text, calls, err)
	}
	if fmt.Sprint((*req)["tools"]) != "[map[function:map[description:Search the web name:web_search parameters:map[type:object]] type:function]]" || (*req)["stream"] != true {
		t.Fatalf("request = %v", *req)
	}
}

func TestAnthropicStreamToolCall(t *testing.T) {
	srv, req := sse(t, "/v1/messages",
		`data: {"type":"message_start","message":{}}`,
		`data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"tu1","name":"web_search","input":{}}}`,
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"query\": \"F1"}}`,
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":" 2026\"}"}}`,
		`data: {"type":"content_block_stop","index":0}`,
		`data: {"type":"message_stop"}`)
	text, calls, err := streamTools(t, provider.NewConn(provider.Anthropic, srv.URL, ""))
	if err != nil || text != "" || len(calls) != 1 || calls[0].Name != "web_search" || string(calls[0].Args) != `{"query": "F1 2026"}` {
		t.Fatalf("text %q, calls %v, err %v", text, calls, err)
	}
	if fmt.Sprint((*req)["tools"]) != "[map[description:Search the web input_schema:map[type:object] name:web_search]]" {
		t.Fatalf("request = %v", *req)
	}
}

// A plain answer with tools offered streams as before and returns no calls; a call without arguments gets {}.
func TestStreamToolsPlainAnswer(t *testing.T) {
	srv, _ := sse(t, "/v1/chat/completions",
		`data: {"choices":[{"delta":{"content":"Hello."}}]}`,
		`data: [DONE]`)
	if text, calls, err := streamTools(t, provider.NewConn(provider.OpenAI, srv.URL, "")); err != nil || text != "Hello." || calls != nil {
		t.Fatalf("text %q, calls %v, err %v", text, calls, err)
	}
	srv, _ = sse(t, "/v1/chat/completions",
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"name":"web_search"}}]}}]}`,
		`data: [DONE]`)
	if _, calls, err := streamTools(t, provider.NewConn(provider.OpenAI, srv.URL, "")); err != nil || len(calls) != 1 || string(calls[0].Args) != "{}" {
		t.Fatalf("calls %v, err %v", calls, err)
	}
}
