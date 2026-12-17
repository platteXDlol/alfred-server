// Package search asks the owner's web search provider (SearXNG, Brave or Tavily)
// and returns short results for the model.
package search

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Decided time limits, like Home Assistant: a search must never make Alfred hang.
const (
	TurnTimeout = 5 * time.Second  // inside a voice turn
	TestTimeout = 10 * time.Second // dashboard test button
)

const (
	maxResults = 5       // snippets only; enough for a spoken answer
	maxBody    = 2 << 20 // provider answer
)

// ErrNotConfigured means the provider, its URL or its API key is not saved.
var ErrNotConfigured = errors.New("Web search is not set up. Choose a search provider in Settings.") //nolint:staticcheck // shown to the owner as is

// Result is one search hit.
type Result struct {
	Title   string
	URL     string
	Snippet string
}

var names = map[string]string{"searxng": "SearXNG", "brave": "Brave", "tavily": "Tavily"}

// Default addresses; a saved URL overrides them (proxy, tests).
var defaultURL = map[string]string{"brave": "https://api.search.brave.com", "tavily": "https://api.tavily.com"}

// noRedirects keeps the API key from going to another host.
var noRedirects = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// Search asks the provider; bound the time with ctx. Errors carry a message for the
// owner (dashboard or spoken) and never contain the API key.
func Search(ctx context.Context, kind, baseURL, apiKey, query string) ([]Result, error) {
	name, ok := names[kind]
	if baseURL == "" {
		baseURL = defaultURL[kind]
	}
	if !ok || baseURL == "" || (kind != "searxng" && apiKey == "") {
		return nil, ErrNotConfigured
	}
	base := strings.TrimRight(baseURL, "/")
	var req *http.Request
	var err error
	switch kind {
	case "searxng":
		req, err = http.NewRequestWithContext(ctx, http.MethodGet, base+"/search?"+url.Values{"q": {query}, "format": {"json"}}.Encode(), nil)
	case "brave":
		req, err = http.NewRequestWithContext(ctx, http.MethodGet, base+"/res/v1/web/search?"+url.Values{
			"q": {query}, "count": {fmt.Sprint(maxResults)}, "text_decorations": {"false"}}.Encode(), nil)
		if err == nil {
			req.Header.Set("X-Subscription-Token", apiKey)
		}
	default: // tavily
		body, _ := json.Marshal(map[string]any{"query": query, "max_results": maxResults})
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, base+"/search", bytes.NewReader(body))
		if err == nil {
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+apiKey)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("%s: invalid URL. Check it in Settings.", name) //nolint:staticcheck // shown to the owner as is
	}
	req.Header.Set("Accept", "application/json")
	res, err := noRedirects.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%s did not answer in time.", name) //nolint:staticcheck // shown to the owner as is
		}
		return nil, fmt.Errorf("Cannot reach %s: %w", name, errors.Unwrap(err)) //nolint:staticcheck // shown to the owner as is
	}
	defer func() { _ = res.Body.Close() }()
	switch {
	case kind == "searxng" && res.StatusCode == http.StatusForbidden:
		return nil, errors.New("SearXNG answered 403: JSON output is disabled. Add 'json' to its search formats.") //nolint:staticcheck // shown to the owner as is
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return nil, fmt.Errorf("%s rejected the API key (HTTP %d). Check it in Settings.", name, res.StatusCode) //nolint:staticcheck // shown to the owner as is
	case res.StatusCode == http.StatusTooManyRequests:
		return nil, fmt.Errorf("%s says too many requests (HTTP 429). Try again later or check your plan.", name) //nolint:staticcheck // shown to the owner as is
	case res.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("%s answered HTTP %d.", name, res.StatusCode) //nolint:staticcheck // shown to the owner as is
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%s did not answer in time.", name) //nolint:staticcheck // shown to the owner as is
		}
		return nil, fmt.Errorf("Cannot read %s's answer: %w", name, err) //nolint:staticcheck // shown to the owner as is
	}
	type hit struct {
		Title       string `json:"title"`
		URL         string `json:"url"`
		Content     string `json:"content"`     // SearXNG, Tavily
		Description string `json:"description"` // Brave
	}
	var ans struct {
		Results []hit `json:"results"`
		Web     struct {
			Results []hit `json:"results"`
		} `json:"web"`
	}
	if err := json.Unmarshal(raw, &ans); err != nil {
		return nil, fmt.Errorf("%s's answer is not a valid search answer. Check the URL.", name) //nolint:staticcheck // shown to the owner as is
	}
	hits := ans.Results
	if kind == "brave" {
		hits = ans.Web.Results
	}
	out := make([]Result, 0, min(len(hits), maxResults))
	for _, h := range hits[:min(len(hits), maxResults)] {
		out = append(out, Result{Title: h.Title, URL: h.URL, Snippet: h.Content + h.Description})
	}
	return out, nil
}

// Test runs a sample query: the dashboard's test button.
func Test(ctx context.Context, kind, baseURL, apiKey string) (string, error) {
	res, err := Search(ctx, kind, baseURL, apiKey, "weather")
	if err != nil {
		return "", err
	}
	if len(res) == 0 {
		return "", fmt.Errorf("%s answered but found nothing for \"weather\". Check its search engines.", names[kind]) //nolint:staticcheck // shown to the owner as is
	}
	if len(res) == 1 {
		return names[kind] + " works: 1 result.", nil
	}
	return fmt.Sprintf("%s works: %d results.", names[kind], len(res)), nil
}
