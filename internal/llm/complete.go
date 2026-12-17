package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/platteXDlol/alfred-server/internal/provider"
)

// Tool is a function the model may call; Schema is the JSON Schema of its arguments.
type Tool struct {
	Name        string
	Description string
	Schema      json.RawMessage
}

// ToolCall is one call the model asked for; Args is a JSON object.
type ToolCall struct {
	Name string
	Args json.RawMessage
}

// Reply is a complete answer: text, tool calls, or both.
type Reply struct {
	Text  string
	Calls []ToolCall
}

// Complete sends one user message with tools and waits for the whole reply (no streaming:
// tool calls are only usable once complete).
func Complete(ctx context.Context, c provider.Conn, model, system, user string, tools []Tool) (Reply, error) {
	path, body := "/v1/chat/completions", map[string]any{"model": model}
	if c.Kind == provider.Anthropic {
		path = "/v1/messages"
		body["max_tokens"], body["system"] = maxTokens, system
		body["messages"] = []Message{{Role: "user", Content: user}}
	} else {
		body["messages"] = []Message{{Role: "system", Content: system}, {Role: "user", Content: user}}
	}
	body["tools"] = toolSpecs(c.Kind, tools)
	b, err := json.Marshal(body)
	if err != nil {
		return Reply{}, err
	}
	res, err := c.Do(ctx, http.MethodPost, path, "application/json", bytes.NewReader(b))
	if err != nil {
		return Reply{}, err
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxLine))
	if err != nil {
		return Reply{}, err
	}
	if c.Kind == provider.Anthropic {
		return anthropicReply(raw)
	}
	return openAIReply(raw)
}

// toolSpecs writes the tools in the provider's format.
func toolSpecs(kind provider.Kind, tools []Tool) []map[string]any {
	ts := make([]map[string]any, len(tools))
	for i, t := range tools {
		if kind == provider.Anthropic {
			ts[i] = map[string]any{"name": t.Name, "description": t.Description, "input_schema": t.Schema}
		} else {
			ts[i] = map[string]any{"type": "function", "function": map[string]any{
				"name": t.Name, "description": t.Description, "parameters": t.Schema}}
		}
	}
	return ts
}

func openAIReply(raw []byte) (Reply, error) {
	var r struct {
		Choices []struct {
			Message struct {
				Content   *string `json:"content"`
				ToolCalls []struct {
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"` // a JSON object as a string
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
		Error *providerError `json:"error"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return Reply{}, fmt.Errorf("invalid model reply: %w", err)
	}
	if r.Error != nil {
		return Reply{}, errors.New(r.Error.Message)
	}
	if len(r.Choices) == 0 {
		return Reply{}, errors.New("model reply without an answer")
	}
	m := r.Choices[0].Message
	var out Reply
	if m.Content != nil {
		out.Text = *m.Content
	}
	for _, tc := range m.ToolCalls {
		out.Calls = append(out.Calls, ToolCall{Name: tc.Function.Name, Args: json.RawMessage(tc.Function.Arguments)})
	}
	return out, nil
}

func anthropicReply(raw []byte) (Reply, error) {
	var r struct {
		Content []struct {
			Type  string          `json:"type"`
			Text  string          `json:"text"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		} `json:"content"`
		Error *providerError `json:"error"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return Reply{}, fmt.Errorf("invalid model reply: %w", err)
	}
	if r.Error != nil {
		return Reply{}, errors.New(r.Error.Message)
	}
	var out Reply
	for _, b := range r.Content {
		switch b.Type {
		case "text":
			out.Text += b.Text
		case "tool_use":
			out.Calls = append(out.Calls, ToolCall{Name: b.Name, Args: b.Input})
		}
	}
	return out, nil
}
