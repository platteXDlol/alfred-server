package provider

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// noRedirects is shared by all provider calls: a redirect could carry the API key to another host.
var noRedirects = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// ErrKeyUnreadable means a stored API key does not open with the current secret.key.
var ErrKeyUnreadable = errors.New("stored API key cannot be decrypted")

// StatusError is a non-2xx answer from a provider.
type StatusError struct{ Code int }

func (e *StatusError) Error() string { return fmt.Sprintf("HTTP %d", e.Code) }

// Conn calls one provider's API: it joins paths to the base URL (with or without /v1)
// and sets the API key header of the provider's kind. Timeouts come from the context.
type Conn struct {
	Kind Kind
	// NoThinking asks a reasoning model to answer at once (package llm).
	NoThinking bool

	base string
	key  string
}

// BaseURL is the provider's base URL as configured.
func (c Conn) BaseURL() string { return c.base }

// NewConn returns a Conn; an empty apiKey sends no key.
func NewConn(kind Kind, baseURL, apiKey string) Conn {
	return Conn{Kind: kind, base: normalizeBaseURL(baseURL), key: apiKey}
}

// Conn returns a connection to the stored provider, or ErrNotFound / ErrKeyUnreadable.
func (s *Store) Conn(ctx context.Context, id string) (Conn, error) {
	p, err := s.Get(ctx, id)
	if err != nil {
		return Conn{}, err
	}
	key, err := s.apiKey(ctx, id)
	if err != nil {
		return Conn{}, err
	}
	return NewConn(p.Kind, p.BaseURL, key), nil
}

// Do sends a request to path (e.g. "/v1/audio/speech"). A non-2xx answer is closed and
// returned as *StatusError; otherwise the caller must close the response body.
func (c Conn) Do(ctx context.Context, method, path, contentType string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint(c.base, path), body)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.Kind == Anthropic {
		req.Header.Set("anthropic-version", "2023-06-01")
		if c.key != "" {
			req.Header.Set("x-api-key", c.key)
		}
	} else if c.key != "" {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	res, err := noRedirects.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		_ = res.Body.Close()
		return nil, &StatusError{Code: res.StatusCode}
	}
	return res, nil
}

// endpoint joins base and path; a base ending in /v1 does not get a second /v1.
func endpoint(base, path string) string {
	if strings.HasSuffix(base, "/v1") {
		return base + strings.TrimPrefix(path, "/v1")
	}
	return base + path
}
