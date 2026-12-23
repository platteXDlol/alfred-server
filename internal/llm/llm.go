// Package llm streams answers from language models: OpenAI-compatible
// (POST /v1/chat/completions) and Anthropic-compatible (POST /v1/messages).
package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/platteXDlol/alfred-server/internal/provider"
)

// Message is one entry of the conversation; Role is "user" or "assistant".
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
	// Used are the tools an assistant message was based on. Without Content it is a tool step of
	// the running turn; Said is what the model said before the calls.
	Used []ToolUse `json:"-"`
	Said string    `json:"-"`
}

// ToolUse is a tool call with its result; Args is a JSON object as text.
type ToolUse struct {
	Name   string `json:"name"`
	Args   string `json:"args"`
	Result string `json:"result"`
}

const (
	maxTokens = 1024    // Anthropic requires a limit; spoken answers are short
	maxLine   = 1 << 20 // one server-sent event line
)

var errEndedEarly = errors.New("answer stream ended early")

// Stream sends the conversation and calls onDelta with each piece of answer text as it
// arrives. It returns when the answer is complete, on a provider error, or with the
// first error of onDelta.
func Stream(ctx context.Context, c provider.Conn, model, system string, messages []Message, onDelta func(string) error) error {
	_, err := StreamTools(ctx, c, model, system, messages, nil, onDelta)
	return err
}

// StreamTools is Stream with tools: text still streams to onDelta; the tool calls the
// model made are returned once the answer is complete.
func StreamTools(ctx context.Context, c provider.Conn, model, system string, messages []Message, tools []Tool, onDelta func(string) error) ([]ToolCall, error) {
	path, body := "/v1/chat/completions", map[string]any{"model": model, "stream": true}
	if len(tools) > 0 {
		body["tools"] = toolSpecs(c.Kind, tools)
	}
	if c.Kind == provider.Anthropic {
		path = "/v1/messages"
		body["messages"], body["max_tokens"] = wire(c.Kind, messages, len(tools) > 0), maxTokens
		if system != "" {
			body["system"] = system
		}
	} else {
		all := messages
		if system != "" {
			all = append([]Message{{Role: "system", Content: system}}, messages...)
		}
		body["messages"] = wire(c.Kind, all, len(tools) > 0)
	}
	res, err := post(ctx, c, path, body)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()

	var acc calls
	parse := openAIEvent
	if c.Kind == provider.Anthropic {
		parse = anthropicEvent
	}
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 0, 64<<10), maxLine)
	for sc.Scan() {
		data, ok := strings.CutPrefix(sc.Text(), "data:")
		if !ok {
			continue // event names, comments and blank lines
		}
		delta, done, err := parse(strings.TrimSpace(data), &acc)
		if err != nil {
			return nil, err
		}
		if delta != "" {
			if err := onDelta(delta); err != nil {
				return nil, err
			}
		}
		if done {
			return acc.list(), nil
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return nil, errEndedEarly
}

// wire writes the messages in the provider's format: tools used in earlier turns become a call and
// its result before the answer. A model that only sees "done" without a call learns to claim things
// (T32). Without tools in the request they are left out, because providers may reject them.
func wire(kind provider.Kind, messages []Message, withTools bool) []any {
	var out []any
	for i, m := range messages {
		if len(m.Used) > 0 && withTools {
			var calls, results []any
			var said any // null without text
			if m.Said != "" {
				said = m.Said
				if kind == provider.Anthropic {
					calls = append(calls, map[string]any{"type": "text", "text": m.Said})
				}
			}
			for j, u := range m.Used {
				id := fmt.Sprintf("call_%d_%d", i, j)
				var args map[string]any
				if json.Unmarshal([]byte(u.Args), &args) != nil || args == nil {
					args = map[string]any{}
				}
				if kind == provider.Anthropic {
					calls = append(calls, map[string]any{"type": "tool_use", "id": id, "name": u.Name, "input": args})
					results = append(results, map[string]any{"type": "tool_result", "tool_use_id": id, "content": u.Result})
					continue
				}
				b, _ := json.Marshal(args) // came from JSON
				calls = append(calls, map[string]any{"type": "function", "id": id, "function": map[string]any{"name": u.Name, "arguments": string(b)}})
				results = append(results, map[string]any{"role": "tool", "tool_call_id": id, "content": u.Result})
			}
			if kind == provider.Anthropic {
				out = append(out, map[string]any{"role": "assistant", "content": calls}, map[string]any{"role": "user", "content": results})
			} else {
				out = append(append(out, map[string]any{"role": "assistant", "content": said, "tool_calls": calls}), results...)
			}
		}
		if m.Content != "" || len(m.Used) == 0 {
			out = append(out, m)
		}
	}
	return out
}

// post sends body, with thinking switched off when c asks for it. The switch is the one of
// llama.cpp, vLLM and SGLang; Anthropic models only think when a request asks for it.
// shortcut: a server that rejects the switch costs one extra request per call; remember it
// per provider if that turns out to be slow.
func post(ctx context.Context, c provider.Conn, path string, body map[string]any) (*http.Response, error) {
	noThinking := c.NoThinking && c.Kind != provider.Anthropic
	if noThinking {
		body["chat_template_kwargs"] = map[string]any{"enable_thinking": false}
	}
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	res, err := c.Do(ctx, http.MethodPost, path, "application/json", bytes.NewReader(b))
	if se, ok := errors.AsType[*provider.StatusError](err); ok && noThinking &&
		(se.Code == http.StatusBadRequest || se.Code == http.StatusUnprocessableEntity) {
		delete(body, "chat_template_kwargs")
		c.NoThinking = false
		return post(ctx, c, path, body)
	}
	return res, err
}

// calls collects tool calls whose arguments arrive in pieces, keyed by the provider's index.
type calls struct {
	order []int
	name  map[int]string
	args  map[int]*strings.Builder
}

func (a *calls) add(i int, name, args string) {
	if a.args == nil {
		a.name, a.args = map[int]string{}, map[int]*strings.Builder{}
	}
	if a.args[i] == nil {
		a.order, a.args[i] = append(a.order, i), &strings.Builder{}
	}
	if name != "" {
		a.name[i] = name
	}
	_, _ = a.args[i].WriteString(args) // never fails
}

func (a *calls) list() []ToolCall {
	var out []ToolCall
	for _, i := range a.order {
		args := a.args[i].String()
		if strings.TrimSpace(args) == "" {
			args = "{}"
		}
		out = append(out, ToolCall{Name: a.name[i], Args: json.RawMessage(args)})
	}
	return out
}

type providerError struct {
	Message string `json:"message"`
}

func openAIEvent(data string, acc *calls) (string, bool, error) {
	if data == "[DONE]" {
		return "", true, nil
	}
	var ev struct {
		Choices []struct {
			Delta struct {
				Content   string `json:"content"`
				ToolCalls []struct {
					Index    int `json:"index"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"delta"`
		} `json:"choices"`
		Error *providerError `json:"error"`
	}
	if err := json.Unmarshal([]byte(data), &ev); err != nil {
		return "", false, fmt.Errorf("invalid stream event: %w", err)
	}
	if ev.Error != nil {
		return "", false, errors.New(ev.Error.Message)
	}
	if len(ev.Choices) == 0 {
		return "", false, nil
	}
	for _, tc := range ev.Choices[0].Delta.ToolCalls {
		acc.add(tc.Index, tc.Function.Name, tc.Function.Arguments)
	}
	return ev.Choices[0].Delta.Content, false, nil
}

func anthropicEvent(data string, acc *calls) (string, bool, error) {
	var ev struct {
		Type         string `json:"type"`
		Index        int    `json:"index"`
		ContentBlock struct {
			Type string `json:"type"`
			Name string `json:"name"`
		} `json:"content_block"`
		Delta struct {
			Type        string `json:"type"`
			Text        string `json:"text"`
			PartialJSON string `json:"partial_json"`
		} `json:"delta"`
		Error *providerError `json:"error"`
	}
	if err := json.Unmarshal([]byte(data), &ev); err != nil {
		return "", false, fmt.Errorf("invalid stream event: %w", err)
	}
	switch {
	case ev.Type == "error" && ev.Error != nil:
		return "", false, errors.New(ev.Error.Message)
	case ev.Type == "message_stop":
		return "", true, nil
	case ev.Type == "content_block_delta" && ev.Delta.Type == "text_delta":
		return ev.Delta.Text, false, nil
	case ev.Type == "content_block_start" && ev.ContentBlock.Type == "tool_use":
		acc.add(ev.Index, ev.ContentBlock.Name, "")
	case ev.Type == "content_block_delta" && ev.Delta.Type == "input_json_delta":
		acc.add(ev.Index, "", ev.Delta.PartialJSON)
	}
	return "", false, nil
}
