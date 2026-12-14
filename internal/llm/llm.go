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
	path, body := "/v1/chat/completions", map[string]any{"model": model, "stream": true}
	if c.Kind == provider.Anthropic {
		path = "/v1/messages"
		body["messages"], body["max_tokens"] = messages, maxTokens
		if system != "" {
			body["system"] = system
		}
	} else {
		all := messages
		if system != "" {
			all = append([]Message{{Role: "system", Content: system}}, messages...)
		}
		body["messages"] = all
	}
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	res, err := c.Do(ctx, http.MethodPost, path, "application/json", bytes.NewReader(b))
	if err != nil {
		return fmt.Errorf("language model: %w", err)
	}
	defer func() { _ = res.Body.Close() }()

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
		delta, done, err := parse(strings.TrimSpace(data))
		if err != nil {
			return fmt.Errorf("language model: %w", err)
		}
		if delta != "" {
			if err := onDelta(delta); err != nil {
				return err
			}
		}
		if done {
			return nil
		}
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("language model: %w", err)
	}
	return fmt.Errorf("language model: %w", errEndedEarly)
}

type providerError struct {
	Message string `json:"message"`
}

func openAIEvent(data string) (string, bool, error) {
	if data == "[DONE]" {
		return "", true, nil
	}
	var ev struct {
		Choices []struct {
			Delta struct {
				Content string `json:"content"`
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
	return ev.Choices[0].Delta.Content, false, nil
}

func anthropicEvent(data string) (string, bool, error) {
	var ev struct {
		Type  string `json:"type"`
		Delta struct {
			Type string `json:"type"`
			Text string `json:"text"`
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
	}
	return "", false, nil
}
