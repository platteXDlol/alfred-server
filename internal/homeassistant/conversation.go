package homeassistant

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Reply is Home Assistant's reaction to a sentence.
type Reply struct {
	Text    string
	Handled bool // false: HA answered with an error (e.g. no_intent_match)
	Answer  bool // Text answers a question; otherwise it confirms an action
}

// Converse hands text to Home Assistant's built-in intents (fast path 1). A text that is not
// handled goes on to a model.
// The agent is fixed, so HA never hands the text to its own LLM.
func Converse(ctx context.Context, baseURL, token, language, text string) (Reply, error) {
	if baseURL == "" || token == "" {
		return Reply{}, ErrNotConfigured
	}
	hc, rt := newHTTPClient(ctx, token)
	body := map[string]string{"text": text, "agent_id": "conversation.home_assistant", "language": language}
	var out struct {
		Response struct {
			ResponseType string `json:"response_type"`
			Speech       struct {
				Plain struct {
					Speech string `json:"speech"`
				} `json:"plain"`
			} `json:"speech"`
		} `json:"response"`
	}
	if err := restJSON(ctx, hc, rt, http.MethodPost, strings.TrimRight(baseURL, "/")+"/api/conversation/process", body, &out); err != nil {
		return Reply{}, err
	}
	switch out.Response.ResponseType {
	case "action_done", "query_answer":
		return Reply{Text: out.Response.Speech.Plain.Speech, Handled: true, Answer: out.Response.ResponseType == "query_answer"}, nil
	default:
		return Reply{}, nil
	}
}

// restJSON calls HA's REST API: sends in (if not nil) and decodes the 200 answer into out.
func restJSON(ctx context.Context, hc *http.Client, rt *recorder, method, url string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := hc.Do(req)
	if err != nil {
		return rt.explain(ctx, err, req.URL.Path)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return rt.explain(ctx, fmt.Errorf("%s %s: HTTP %d", method, req.URL.Path, res.StatusCode), req.URL.Path)
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxBody)).Decode(out); err != nil {
		return rt.explain(ctx, err, req.URL.Path)
	}
	return nil
}
