package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// ContextSize asks the provider how many tokens of context the model runs with; 0 = unknown.
// It prefers the size the server actually runs with over the model's maximum, because a
// prompt above the running size overflows (Ollama runs models with 4096 unless set).
func (c Conn) ContextSize(ctx context.Context, model string) int {
	if c.Kind == Anthropic {
		return 200000 // every current Claude model
	}
	// vLLM (max_model_len), OpenRouter (context_length) and similar list it per model.
	var list struct {
		Data []struct {
			ID               string `json:"id"`
			MaxModelLen      int    `json:"max_model_len"`
			ContextLength    int    `json:"context_length"`
			MaxContextLength int    `json:"max_context_length"`
			ContextWindow    int    `json:"context_window"`
		} `json:"data"`
	}
	if c.getJSON(ctx, "/v1/models", &list) == nil {
		for _, m := range list.Data {
			if n := max(m.MaxModelLen, m.ContextLength, m.MaxContextLength, m.ContextWindow); m.ID == model && n > 0 {
				return n
			}
		}
	}
	// The other servers answer at their root, not under /v1.
	root := Conn{Kind: c.Kind, base: strings.TrimSuffix(c.base, "/v1"), key: c.key}
	var props struct { // llama.cpp: the running size (its /v1/models only has the training size)
		Default struct {
			NCtx int `json:"n_ctx"`
		} `json:"default_generation_settings"`
	}
	if root.getJSON(ctx, "/props", &props) == nil && props.Default.NCtx > 0 {
		return props.Default.NCtx
	}
	var lms struct { // LM Studio
		Loaded int `json:"loaded_context_length"`
	}
	if root.getJSON(ctx, "/api/v0/models/"+url.PathEscape(model), &lms) == nil && lms.Loaded > 0 {
		return lms.Loaded
	}
	return root.ollamaContext(ctx, model)
}

var numCtx = regexp.MustCompile(`(?m)^num_ctx\s+(\d+)`)

// ollamaContext: num_ctx of the model, else the size it is loaded with, else Ollama's default.
func (c Conn) ollamaContext(ctx context.Context, model string) int {
	body, _ := json.Marshal(map[string]string{"model": model})
	var show struct{ Parameters string }
	if c.requestJSON(ctx, http.MethodPost, "/api/show", strings.NewReader(string(body)), &show) != nil {
		return 0 // not Ollama
	}
	if m := numCtx.FindStringSubmatch(show.Parameters); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	var ps struct {
		Models []struct {
			Name, Model   string
			ContextLength int `json:"context_length"`
		}
	}
	if c.getJSON(ctx, "/api/ps", &ps) == nil {
		for _, m := range ps.Models {
			if (m.Name == model || m.Model == model) && m.ContextLength > 0 {
				return m.ContextLength
			}
		}
	}
	return 4096 // Ollama's default num_ctx
}
