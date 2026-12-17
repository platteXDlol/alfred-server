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
	rt := &recorder{ctx: ctx, token: token}
	base := strings.TrimRight(baseURL, "/")
	hc := &http.Client{
		Transport: rt,
		// Never follow a redirect: the token would go along to another host.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	transport := &mcp.StreamableClientTransport{
		Endpoint:             base + endpoint,
		HTTPClient:           hc,
		MaxRetries:           -1,   // fail fast instead of reconnecting
		DisableStandaloneSSE: true, // a short session needs no server notifications
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "alfred-server"}, nil)
	cs, err := client.Connect(ctx, transport, nil)
	if err != nil {
		return nil, rt.explain(ctx, err)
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
// shortcut: REST failures reuse the MCP messages (e.g. 404 names the MCP endpoint); fine while
// /api/config always exists in HA, give REST its own messages when T12 adds more REST calls.
func (s *Session) Version(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+"/api/config", nil)
	if err != nil {
		return "", err
	}
	res, err := s.http.Do(req)
	if err != nil {
		return "", s.rt.explain(ctx, err)
	}
	defer func() { _ = res.Body.Close() }()
	var cfg struct {
		Version string `json:"version"`
	}
	if res.StatusCode != http.StatusOK {
		return "", s.rt.explain(ctx, fmt.Errorf("GET /api/config: HTTP %d", res.StatusCode))
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxBody)).Decode(&cfg); err != nil {
		return "", s.rt.explain(ctx, err)
	}
	return cfg.Version, nil
}

// Tools lists the tools Home Assistant offers.
func (s *Session) Tools(ctx context.Context) ([]*mcp.Tool, error) {
	var tools []*mcp.Tool
	for tool, err := range s.cs.Tools(ctx, nil) {
		if err != nil {
			return nil, s.rt.explain(ctx, err)
		}
		if tools = append(tools, tool); len(tools) > maxTools {
			return nil, fmt.Errorf("Home Assistant lists more than %d tools.", maxTools) //nolint:staticcheck // shown to the owner as is
		}
	}
	return tools, nil
}

// Close ends the session.
func (s *Session) Close() error { return s.cs.Close() }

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

// explain turns a failure into a message for the owner.
func (r *recorder) explain(ctx context.Context, err error) error {
	r.mu.Lock()
	status, netErr := r.status, r.netErr
	r.mu.Unlock()
	var msg string
	switch {
	case ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded):
		msg = "Home Assistant did not answer in time."
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		msg = fmt.Sprintf("Home Assistant rejected the access token (HTTP %d). Create a new long-lived access token in your Home Assistant profile.", status)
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
