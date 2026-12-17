package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// fakeHA serves a Home Assistant double: MCP with two tools at /api/mcp/assist, REST /api/config.
func fakeHA(t *testing.T) *httptest.Server {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "home-assistant", Version: "2026.12.1"}, nil)
	noop := func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{}, nil
	}
	for _, name := range []string{"HassTurnOn", "HassTurnOff"} {
		srv.AddTool(&mcp.Tool{Name: name, InputSchema: map[string]any{"type": "object"}}, noop)
	}
	mux := http.NewServeMux()
	mux.Handle("/api/mcp/assist", mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil))
	mux.HandleFunc("GET /api/config", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"version": "2026.12.1"}`))
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts
}

func (a *testAPI) testHA(c *http.Client) (ok bool, message string) {
	a.t.Helper()
	r := a.do(c, "POST", "/settings/home-assistant/test", "")
	expect(a.t, r, http.StatusOK, "")
	if strings.Contains(r.body["message"].(string), leakCanary) {
		a.t.Fatalf("message contains the token: %v", r.body)
	}
	return r.body["ok"].(bool), r.body["message"].(string)
}

func TestHomeAssistantTest(t *testing.T) {
	a := newTestAPI(t)
	c := a.loggedIn()

	if ok, msg := a.testHA(c); ok || !strings.Contains(msg, "not set up") {
		t.Errorf("not configured: ok=%v %q", ok, msg)
	}

	ha := fakeHA(t)
	expect(t, a.do(c, "PATCH", "/settings", `{"homeAssistant": {"url": "`+ha.URL+`", "token": "`+leakCanary+`"}}`), http.StatusOK, "")
	if ok, msg := a.testHA(c); !ok || msg != "Connected to Home Assistant 2026.12.1. 2 tools available." {
		t.Errorf("connected: ok=%v %q", ok, msg)
	}

	ha.Close() // Home Assistant is down
	if ok, msg := a.testHA(c); ok || !strings.Contains(msg, "Cannot reach Home Assistant") {
		t.Errorf("down: ok=%v %q", ok, msg)
	}

	// A replaced secret.key must not end in a 500: the owner needs to enter the token again.
	if _, err := a.db.Exec("UPDATE settings SET ha_token_enc = 'v1:00:00'"); err != nil {
		t.Fatal(err)
	}
	if ok, msg := a.testHA(c); ok || !strings.Contains(msg, "enter the token again") {
		t.Errorf("unreadable token: ok=%v %q", ok, msg)
	}

	expect(t, a.do(a.client(), "POST", "/settings/home-assistant/test", ""), http.StatusUnauthorized, "unauthorized")
}
