// Package homeassistant talks to Home Assistant's MCP server (Streamable HTTP, long-lived
// access token). Each use opens its own short session.
package homeassistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Decided time limits: Home Assistant must never make Alfred hang.
const (
	TurnTimeout = 3 * time.Second  // inside a voice turn
	TestTimeout = 10 * time.Second // dashboard test button
)

const (
	maxTools = 500
	maxBody  = 1 << 20 // REST answers
	// Only the Assist API (voice control): /api/mcp would add HA's admin tools
	// (delete areas, change core config), which an LLM must not reach.
	endpoint = "/api/mcp/assist"
)

// ErrNotConfigured means the URL or the token is not saved.
var ErrNotConfigured = errors.New("Home Assistant is not set up. Enter its URL and a long-lived access token in Settings.") //nolint:staticcheck // shown to the owner as is

// Session is one MCP session with Home Assistant. Close it after use.
type Session struct {
	cs   *mcp.ClientSession
	rt   *recorder
	http *http.Client
	base string
}

// Connect opens a session that lives until ctx ends: bound the time with ctx.
// Errors carry a message for the owner (dashboard or spoken); they never contain the token.
func Connect(ctx context.Context, baseURL, token string) (*Session, error) {
	if baseURL == "" || token == "" {
		return nil, ErrNotConfigured
	}
	hc, rt := newHTTPClient(ctx, token)
	base := strings.TrimRight(baseURL, "/")
	transport := &mcp.StreamableClientTransport{
		Endpoint:             base + endpoint,
		HTTPClient:           hc,
		MaxRetries:           -1,   // fail fast instead of reconnecting
		DisableStandaloneSSE: true, // a short session needs no server notifications
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "alfred-server"}, nil)
	cs, err := client.Connect(ctx, transport, nil)
	if err != nil {
		return nil, rt.explain(ctx, err, endpoint)
	}
	return &Session{cs: cs, rt: rt, http: hc, base: base}, nil
}

// Test connects and lists the tools: the dashboard's test button. The error
// message is for the owner.
func Test(ctx context.Context, baseURL, token string) (string, error) {
	s, err := Connect(ctx, baseURL, token)
	if err != nil {
		return "", err
	}
	defer func() { _ = s.Close() }()
	tools, err := s.Tools(ctx)
	if err != nil {
		return "", err
	}
	version, err := s.Version(ctx)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Connected to Home Assistant %s. %d tools available.", version, len(tools)), nil
}

// Version asks the REST API (GET /api/config): HA's MCP handshake has an empty version.
func (s *Session) Version(ctx context.Context) (string, error) {
	var cfg struct {
		Version string `json:"version"`
	}
	err := restJSON(ctx, s.http, s.rt, http.MethodGet, s.base+"/api/config", nil, &cfg)
	return cfg.Version, err
}

// Tools lists the tools Home Assistant offers.
func (s *Session) Tools(ctx context.Context) ([]*mcp.Tool, error) {
	var tools []*mcp.Tool
	for tool, err := range s.cs.Tools(ctx, nil) {
		if err != nil {
			return nil, s.rt.explain(ctx, err, endpoint)
		}
		if tools = append(tools, tool); len(tools) > maxTools {
			return nil, fmt.Errorf("Home Assistant lists more than %d tools.", maxTools) //nolint:staticcheck // shown to the owner as is
		}
	}
	return tools, nil
}

// Call runs one tool and returns its text for the model. A tool-level failure (e.g. an
// unknown device) is text starting with "Error: ", so the model can explain it; err is
// only for a failed connection and carries an owner message.
func (s *Session) Call(ctx context.Context, name string, args json.RawMessage) (string, error) {
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	if !json.Valid(args) {
		return "Error: the arguments are not valid JSON.", nil
	}
	res, err := s.cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return "", s.rt.explain(ctx, err, endpoint)
	}
	var text []string
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			text = append(text, t.Text)
		}
	}
	out := strings.Join(text, "\n")
	if res.IsError {
		out = "Error: " + out
	}
	return out, nil
}

// Close ends the session.
func (s *Session) Close() error { return s.cs.Close() }

// newHTTPClient returns a client that sends the token, never follows a redirect (the
// token would go along to another host) and ends every request when ctx ends.
func newHTTPClient(ctx context.Context, token string) (*http.Client, *recorder) {
	rt := &recorder{ctx: ctx, token: token}
	return &http.Client{
		Transport:     rt,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, rt
}

// recorder adds the token, ends every request when the session's ctx ends (the SDK
// sends some requests, e.g. its cancel notice, with a context that ignores our deadline),
// and remembers the last HTTP status or network error, because the SDK only reports them as text.
type recorder struct {
	ctx   context.Context
	token string

	mu     sync.Mutex
	status int
	netErr error
}

func (r *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := r.ctx.Err(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(req.Context())
	stop := context.AfterFunc(r.ctx, cancel)
	end := func() { stop(); cancel() }
	req = req.Clone(ctx)
	req.Header.Set("Authorization", "Bearer "+r.token)
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		end()
	} else {
		res.Body = &endBody{ReadCloser: res.Body, end: end}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case err != nil:
		r.netErr = err
	case res.StatusCode >= 300:
		r.status = res.StatusCode
	}
	return res, err
}

// endBody releases the request's context when the body is closed.
type endBody struct {
	io.ReadCloser
	end func()
}

func (b *endBody) Close() error {
	defer b.end()
	return b.ReadCloser.Close()
}

// explain turns a failure at path (MCP endpoint or REST path) into a message for the owner.
func (r *recorder) explain(ctx context.Context, err error, path string) error {
	r.mu.Lock()
	status, netErr := r.status, r.netErr
	r.mu.Unlock()
	var msg string
	switch {
	case ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded):
		msg = "Home Assistant did not answer in time."
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		msg = fmt.Sprintf("Home Assistant rejected the access token (HTTP %d). Create a new long-lived access token in your Home Assistant profile.", status)
	case (status == http.StatusNotFound || status == http.StatusMethodNotAllowed) && path != endpoint:
		msg = fmt.Sprintf("Home Assistant has no %s (HTTP %d).", path, status)
	case status == http.StatusNotFound || status == http.StatusMethodNotAllowed:
		msg = fmt.Sprintf("Home Assistant has no MCP endpoint at %s (HTTP %d). Add the \"Model Context Protocol Server\" integration in Home Assistant and allow it to use Assist.", endpoint, status)
	case status != 0:
		msg = fmt.Sprintf("Home Assistant answered HTTP %d.", status)
	case netErr != nil:
		msg = "Cannot reach Home Assistant: " + netErr.Error()
	default:
		msg = "Home Assistant's answer is not a valid answer. Check the URL."
	}
	return &Error{Message: msg, Err: err}
}

// Error is a failure with a message for the owner.
type Error struct {
	Message string
	Err     error
}

func (e *Error) Error() string { return e.Message }
func (e *Error) Unwrap() error { return e.Err }
