package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/platteXDlol/alfred-server/internal/provider"
)

// sse answers every request with the given server-sent event lines and records the request body.
func sse(t *testing.T, path string, lines ...string) (*httptest.Server, *map[string]any) {
	t.Helper()
	req := map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != path {
			http.NotFound(w, r)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "text/event-stream")
		for _, l := range lines {
			_, _ = fmt.Fprintf(w, "%s\n\n", l)
			w.(http.Flusher).Flush()
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &req
}

func collect(t *testing.T, c provider.Conn) (string, error) {
	t.Helper()
	var out []string
	err := Stream(context.Background(), c, "m1", "You are Alfred.", []Message{{Role: "user", Content: "Hi"}}, func(d string) error {
		out = append(out, d)
		return nil
	})
	return strings.Join(out, "|"), err
}

func TestOpenAIStream(t *testing.T) {
	srv, req := sse(t, "/v1/chat/completions",
		`data: {"choices":[{"delta":{"role":"assistant"}}]}`,
		`data: {"choices":[{"delta":{"content":"Good "}}]}`,
		`: keep-alive comment`,
		`data: {"choices":[{"delta":{"content":"evening."}}]}`,
		`data: {"choices":[]}`,
		`data: [DONE]`)
	got, err := collect(t, provider.NewConn(provider.OpenAI, srv.URL+"/v1", ""))
	if err != nil || got != "Good |evening." {
		t.Fatalf("deltas = %q, %v", got, err)
	}
	if fmt.Sprint((*req)["messages"]) != "[map[content:You are Alfred. role:system] map[content:Hi role:user]]" || (*req)["stream"] != true || (*req)["model"] != "m1" {
		t.Fatalf("request = %v", *req)
	}
}

func TestAnthropicStream(t *testing.T) {
	srv, req := sse(t, "/v1/messages",
		"event: message_start\ndata: {\"type\":\"message_start\"}",
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"Hello \"}}",
		"event: ping\ndata: {\"type\":\"ping\"}",
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"sir.\"}}",
		"event: message_stop\ndata: {\"type\":\"message_stop\"}")
	got, err := collect(t, provider.NewConn(provider.Anthropic, srv.URL, "sk"))
	if err != nil || got != "Hello |sir." {
		t.Fatalf("deltas = %q, %v", got, err)
	}
	if (*req)["system"] != "You are Alfred." || fmt.Sprint((*req)["messages"]) != "[map[content:Hi role:user]]" || (*req)["max_tokens"] == nil || (*req)["stream"] != true {
		t.Fatalf("request = %v", *req)
	}
}

func TestStreamErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		kind  provider.Kind
		path  string
		lines []string
		want  string
	}{
		"openai error in stream":   {provider.OpenAI, "/v1/chat/completions", []string{`data: {"error":{"message":"model not found"}}`}, "model not found"},
		"openai ends without DONE": {provider.OpenAI, "/v1/chat/completions", []string{`data: {"choices":[{"delta":{"content":"Hi"}}]}`}, "ended early"},
		"anthropic error event":    {provider.Anthropic, "/v1/messages", []string{"event: error\ndata: {\"type\":\"error\",\"error\":{\"message\":\"Overloaded\"}}"}, "Overloaded"},
		"anthropic ends early":     {provider.Anthropic, "/v1/messages", []string{"event: message_start\ndata: {\"type\":\"message_start\"}"}, "ended early"},
		"openai not JSON":          {provider.OpenAI, "/v1/chat/completions", []string{`data: {oops`}, "invalid"},
	} {
		srv, _ := sse(t, tc.path, tc.lines...)
		if _, err := collect(t, provider.NewConn(tc.kind, srv.URL, "")); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to mention %q", name, err, tc.want)
		}
	}
}

// A failing callback (e.g. the device went away) stops the stream with its error.
func TestCallbackErrorStops(t *testing.T) {
	srv, _ := sse(t, "/v1/chat/completions",
		`data: {"choices":[{"delta":{"content":"a"}}]}`,
		`data: {"choices":[{"delta":{"content":"b"}}]}`,
		`data: [DONE]`)
	calls := 0
	stop := fmt.Errorf("stop")
	err := Stream(context.Background(), provider.NewConn(provider.OpenAI, srv.URL, ""), "m", "", []Message{{Role: "user", Content: "x"}}, func(string) error {
		calls++
		return stop
	})
	if !errors.Is(err, stop) || calls != 1 {
		t.Fatalf("err = %v after %d calls", err, calls)
	}
}
