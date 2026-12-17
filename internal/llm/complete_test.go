package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/platteXDlol/alfred-server/internal/provider"
)

var turnOff = Tool{
	Name:        "HassTurnOff",
	Description: "Turns off a device",
	Schema:      json.RawMessage(`{"type":"object","properties":{"name":{"type":"string"}}}`),
}

// answer replies to path with body (JSON) and records the request body.
func answer(t *testing.T, path, body string) (*httptest.Server, *map[string]any) {
	t.Helper()
	req := map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != path {
			http.NotFound(w, r)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &req
}

func complete(t *testing.T, c provider.Conn) (Reply, error) {
	t.Helper()
	return Complete(context.Background(), c, "m1", "You are Alfred.", "turn off the lamp", []Tool{turnOff})
}

func TestOpenAIComplete(t *testing.T) {
	srv, req := answer(t, "/v1/chat/completions", `{"choices":[{"message":{"role":"assistant","content":null,
		"tool_calls":[{"id":"c1","type":"function","function":{"name":"HassTurnOff","arguments":"{\"name\":\"lamp\"}"}}]}}]}`)
	got, err := complete(t, provider.NewConn(provider.OpenAI, srv.URL, ""))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Calls) != 1 || got.Calls[0].Name != "HassTurnOff" || string(got.Calls[0].Args) != `{"name":"lamp"}` || got.Text != "" {
		t.Fatalf("reply = %+v", got)
	}
	if fmt.Sprint((*req)["tools"]) != "[map[function:map[description:Turns off a device name:HassTurnOff parameters:map[properties:map[name:map[type:string]] type:object]] type:function]]" ||
		fmt.Sprint((*req)["messages"]) != "[map[content:You are Alfred. role:system] map[content:turn off the lamp role:user]]" ||
		(*req)["model"] != "m1" || (*req)["stream"] != nil {
		t.Fatalf("request = %v", *req)
	}

	srv, _ = answer(t, "/v1/chat/completions", `{"choices":[{"message":{"role":"assistant","content":"You're welcome."}}]}`)
	if got, err := complete(t, provider.NewConn(provider.OpenAI, srv.URL, "")); err != nil || got.Text != "You're welcome." || got.Calls != nil {
		t.Fatalf("text reply = %+v, %v", got, err)
	}
}

func TestAnthropicComplete(t *testing.T) {
	srv, req := answer(t, "/v1/messages", `{"content":[{"type":"text","text":"Sure."},
		{"type":"tool_use","id":"tu1","name":"HassTurnOff","input":{"name":"lamp"}}],"stop_reason":"tool_use"}`)
	got, err := complete(t, provider.NewConn(provider.Anthropic, srv.URL, ""))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Calls) != 1 || got.Calls[0].Name != "HassTurnOff" || string(got.Calls[0].Args) != `{"name":"lamp"}` || got.Text != "Sure." {
		t.Fatalf("reply = %+v", got)
	}
	if fmt.Sprint((*req)["tools"]) != "[map[description:Turns off a device input_schema:map[properties:map[name:map[type:string]] type:object] name:HassTurnOff]]" ||
		(*req)["system"] != "You are Alfred." || fmt.Sprint((*req)["messages"]) != "[map[content:turn off the lamp role:user]]" ||
		(*req)["max_tokens"] == nil {
		t.Fatalf("request = %v", *req)
	}
}

func TestCompleteErrors(t *testing.T) {
	for name, c := range map[string]struct {
		kind provider.Kind
		path string
		body string
	}{
		"openai error":     {provider.OpenAI, "/v1/chat/completions", `{"error":{"message":"model not found"}}`},
		"openai no choice": {provider.OpenAI, "/v1/chat/completions", `{"choices":[]}`},
		"anthropic error":  {provider.Anthropic, "/v1/messages", `{"type":"error","error":{"message":"overloaded"}}`},
		"not json":         {provider.OpenAI, "/v1/chat/completions", `<html>`},
	} {
		t.Run(name, func(t *testing.T) {
			srv, _ := answer(t, c.path, c.body)
			if got, err := complete(t, provider.NewConn(c.kind, srv.URL, "")); err == nil {
				t.Fatalf("no error, reply %+v", got)
			}
		})
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) }))
	defer srv.Close()
	if _, err := complete(t, provider.NewConn(provider.OpenAI, srv.URL, "")); err == nil {
		t.Fatal("500: no error")
	}
}
