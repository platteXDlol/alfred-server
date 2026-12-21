package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Each server answers only its own endpoints; everything else is 404, like the real ones.
func TestContextSize(t *testing.T) {
	for _, c := range []struct {
		name   string
		routes map[string]string // "METHOD /path" → JSON body
		v1     bool              // base URL ends in /v1
		want   int
	}{
		{"vLLM max_model_len", map[string]string{"GET /v1/models": `{"data":[{"id":"other","max_model_len":1},{"id":"qwen","max_model_len":32768}]}`}, false, 32768},
		{"OpenRouter context_length", map[string]string{"GET /v1/models": `{"data":[{"id":"qwen","context_length":131072}]}`}, true, 131072},
		{"llama.cpp runtime n_ctx, not n_ctx_train", map[string]string{
			"GET /v1/models": `{"data":[{"id":"qwen","meta":{"n_ctx_train":131072}}]}`,
			"GET /props":     `{"default_generation_settings":{"n_ctx":8192}}`,
		}, true, 8192},
		{"LM Studio loaded size", map[string]string{"GET /api/v0/models/qwen": `{"id":"qwen","max_context_length":131072,"loaded_context_length":16384}`}, false, 16384},
		{"Ollama num_ctx parameter", map[string]string{"POST /api/show": `{"parameters":"stop \"<|im_end|>\"\nnum_ctx 16384\ntemperature 0.7","model_info":{"qwen2.context_length":32768}}`}, true, 16384},
		{"Ollama running model", map[string]string{
			"POST /api/show": `{"parameters":"","model_info":{"qwen2.context_length":32768}}`,
			"GET /api/ps":    `{"models":[{"name":"qwen","model":"qwen","context_length":8192}]}`,
		}, false, 8192},
		{"Ollama default, not the model maximum", map[string]string{
			"POST /api/show": `{"model_info":{"qwen2.context_length":32768}}`,
			"GET /api/ps":    `{"models":[]}`,
		}, false, 4096},
		{"nothing known", map[string]string{"GET /v1/models": `{"data":[{"id":"qwen"}]}`}, false, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, ok := c.routes[r.Method+" "+r.URL.Path]
				if !ok {
					http.NotFound(w, r)
					return
				}
				_, _ = w.Write([]byte(body))
			}))
			defer srv.Close()
			base := srv.URL
			if c.v1 {
				base += "/v1"
			}
			if got := NewConn(OpenAI, base, "").ContextSize(context.Background(), "qwen"); got != c.want {
				t.Errorf("ContextSize = %d, want %d", got, c.want)
			}
		})
	}
}

func TestContextSizeAnthropic(t *testing.T) {
	if got := NewConn(Anthropic, "http://unused", "").ContextSize(context.Background(), "claude-sonnet-4-5"); got != 200000 {
		t.Fatalf("ContextSize = %d", got)
	}
}
