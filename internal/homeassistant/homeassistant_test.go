package homeassistant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const leakMarker = "ha-token-must-never-leak" // the token in tests; must never show up in a message

// fakeHA serves a Home Assistant double: MCP with two tools at /api/mcp/assist and
// REST GET /api/config, which needs the token.
func fakeHA(t *testing.T, wrap func(http.Handler) http.Handler) *httptest.Server {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "home-assistant", Version: "2026.12.1"}, nil)
	// Echoes the call; {"name":"nowhere"} is a tool-level error, like HA's for an unknown device.
	noop := func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := string(req.Params.Arguments)
		return &mcp.CallToolResult{
			IsError: strings.Contains(args, "nowhere"),
			Content: []mcp.Content{&mcp.TextContent{Text: req.Params.Name + " " + args}},
		}, nil
	}
	for _, name := range []string{"HassTurnOn", "HassTurnOff"} {
		srv.AddTool(&mcp.Tool{Name: name, InputSchema: map[string]any{"type": "object"}}, noop)
	}
	var h http.Handler = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil)
	if wrap != nil {
		h = wrap(h)
	}
	mux := http.NewServeMux()
	mux.Handle("/api/mcp/assist", h)
	mux.HandleFunc("GET /api/config", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+leakMarker {
			http.Error(w, "401: Unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"version": "2026.12.1", "location_name": "Home"}`))
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts
}

// connectErr connects and returns the owner message of the error it expects.
func connectErr(t *testing.T, ctx context.Context, url string) string {
	t.Helper()
	s, err := Connect(ctx, url, leakMarker)
	if err == nil {
		_ = s.Close()
		t.Fatal("Connect succeeded, want an error")
	}
	if strings.Contains(err.Error(), leakMarker) {
		t.Fatalf("error contains the token: %v", err)
	}
	return err.Error()
}

func TestConnectListsVersionAndTools(t *testing.T) {
	var gotAuth string
	ts := fakeHA(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			next.ServeHTTP(w, r)
		})
	})
	for _, base := range []string{ts.URL, ts.URL + "/"} { // trailing slash in the saved URL is fine
		s, err := Connect(context.Background(), base, leakMarker)
		if err != nil {
			t.Fatalf("%s: %v", base, err)
		}
		tools, err := s.Tools(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		version, err := s.Version(context.Background())
		if err != nil || version != "2026.12.1" || len(tools) != 2 || tools[0].Name != "HassTurnOff" {
			t.Errorf("version %q (%v), tools %v", version, err, tools)
		}
		if gotAuth != "Bearer "+leakMarker {
			t.Errorf("Authorization = %q", gotAuth)
		}
		if err := s.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}
}

func TestConnectFailuresHaveOwnerMessages(t *testing.T) {
	status := func(code int) func(http.Handler) http.Handler {
		return func(http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, "echo "+leakMarker, code)
			})
		}
	}
	stolen := false
	thief := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { stolen = true }))
	t.Cleanup(thief.Close)
	cases := map[string]struct {
		wrap    func(http.Handler) http.Handler
		message string
	}{
		"bad token":    {status(http.StatusUnauthorized), "access token"},
		"forbidden":    {status(http.StatusForbidden), "access token"},
		"no mcp":       {status(http.StatusNotFound), "/api/mcp/assist"},
		"server error": {status(http.StatusInternalServerError), "HTTP 500"},
		"redirect": {func(http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, thief.URL+"/api/mcp/assist", http.StatusFound)
			})
		}, "HTTP 302"},
		"not mcp": {func(http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>")) })
		}, "not a valid answer"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			ts := fakeHA(t, c.wrap)
			if msg := connectErr(t, context.Background(), ts.URL); !strings.Contains(msg, c.message) {
				t.Fatalf("message %q, want it to contain %q", msg, c.message)
			}
		})
	}
	if stolen {
		t.Error("the redirect was followed; the token went to another host")
	}
}

func TestUnreachable(t *testing.T) {
	ts := httptest.NewServer(http.NotFoundHandler())
	ts.Close() // nothing listens there now
	if msg := connectErr(t, context.Background(), ts.URL); !strings.Contains(msg, "Cannot reach Home Assistant") {
		t.Fatalf("message %q", msg)
	}
}

func TestNotConfigured(t *testing.T) {
	for _, c := range [][2]string{{"", leakMarker}, {"http://ha:8123", ""}} {
		_, err := Connect(context.Background(), c[0], c[1])
		if !errors.Is(err, ErrNotConfigured) {
			t.Fatalf("Connect(%q, leakMarker set=%t) err = %v, want ErrNotConfigured", c[0], c[1] != "", err)
		}
	}
}

// Given HA hangs, Alfred says so within the time limit instead of hanging.
func TestHangingHomeAssistantEndsAtTheTimeLimit(t *testing.T) {
	release := make(chan struct{})
	ts := fakeHA(t, func(http.Handler) http.Handler {
		return http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			select {
			case <-release:
			case <-r.Context().Done():
			}
		})
	})
	t.Cleanup(func() { close(release) })
	const limit = 200 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	start := time.Now()
	msg := connectErr(t, ctx, ts.URL)
	if took := time.Since(start); took > limit+500*time.Millisecond {
		t.Errorf("took %s, limit %s", took, limit)
	}
	if !strings.Contains(msg, "did not answer in time") {
		t.Fatalf("message %q", msg)
	}
}

// HA answers the handshake but hangs on the tool list: the session's ctx still ends it.
func TestHangingToolListEndsAtTheTimeLimit(t *testing.T) {
	release := make(chan struct{})
	ts := fakeHA(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			if bytes.Contains(body, []byte(`"tools/list"`)) {
				select {
				case <-release:
				case <-r.Context().Done():
				}
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			next.ServeHTTP(w, r)
		})
	})
	t.Cleanup(func() { close(release) })
	const limit = 300 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	start := time.Now()
	s, err := Connect(ctx, ts.URL, leakMarker)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Tools(ctx)
	_ = s.Close()
	if took := time.Since(start); took > limit+500*time.Millisecond {
		t.Errorf("took %s, limit %s", took, limit)
	}
	if err == nil || !strings.Contains(err.Error(), "did not answer in time") {
		t.Fatalf("err = %v", err)
	}
}

func TestTimeLimits(t *testing.T) {
	if TurnTimeout != 3*time.Second || TestTimeout != 10*time.Second {
		t.Fatalf("TurnTimeout %s, TestTimeout %s; decided: 3 s and 10 s", TurnTimeout, TestTimeout)
	}
}

func TestCall(t *testing.T) {
	s, err := Connect(context.Background(), fakeHA(t, nil).URL, leakMarker)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	for _, c := range []struct{ args, want string }{
		{`{"name":"lamp"}`, `HassTurnOff {"name":"lamp"}`},
		{`{"name":"nowhere"}`, `Error: HassTurnOff {"name":"nowhere"}`}, // for the model to explain, not a connection error
		{`{"name":`, `Error: the arguments are not valid JSON.`},        // a small model's typo never reaches HA
		{``, `HassTurnOff {}`},
	} {
		got, err := s.Call(context.Background(), "HassTurnOff", json.RawMessage(c.args))
		if err != nil || got != c.want {
			t.Errorf("Call(%s) = %q, %v; want %q", c.args, got, err, c.want)
		}
	}
}

// HA hangs while running a tool: the session's ctx ends it with an owner message.
func TestHangingToolCallEndsAtTheTimeLimit(t *testing.T) {
	release := make(chan struct{})
	ts := fakeHA(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			if bytes.Contains(body, []byte(`"tools/call"`)) {
				select {
				case <-release:
				case <-r.Context().Done():
				}
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			next.ServeHTTP(w, r)
		})
	})
	t.Cleanup(func() { close(release) })
	const limit = 300 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	s, err := Connect(ctx, ts.URL, leakMarker)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err = s.Call(ctx, "HassTurnOff", json.RawMessage(`{}`))
	_ = s.Close()
	if took := time.Since(start); took > limit+500*time.Millisecond {
		t.Errorf("took %s, limit %s", took, limit)
	}
	if _, ok := errors.AsType[*Error](err); !ok || !strings.Contains(err.Error(), "did not answer in time") {
		t.Fatalf("err = %v", err)
	}
}
