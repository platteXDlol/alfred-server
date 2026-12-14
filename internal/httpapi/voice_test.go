package httpapi

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// ServeBrowser echoes every byte, like a device link that answers each event, until the
// socket or ctx ends.
func (p *fakePresence) ServeBrowser(ctx context.Context, nc net.Conn) {
	stop := context.AfterFunc(ctx, func() { _ = nc.Close() })
	defer stop()
	_, _ = io.Copy(nc, nc)
	_ = nc.Close()
}

// dialVoice opens the voice WebSocket with c's session cookie. The contract test server
// cannot switch protocols, so the upgrade runs on a plain server with the same handler.
func (a *testAPI) dialVoice(c *http.Client) *websocket.Conn {
	a.t.Helper()
	raw := httptest.NewServer(a.handler)
	a.t.Cleanup(raw.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ws, res, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(raw.URL, "http")+"/api/v1/voice", &websocket.DialOptions{
		HTTPClient: c, // its cookie jar sends the session (cookies ignore the port)
		HTTPHeader: http.Header{"Origin": {raw.URL}},
	})
	if res != nil && res.Body != nil {
		_ = res.Body.Close()
	}
	if err != nil {
		a.t.Fatalf("dial: %v (status %v)", err, res)
	}
	a.t.Cleanup(func() { _ = ws.CloseNow() })
	return ws
}

// closed waits until the server ends the socket and returns the close status (-1 if none).
func closed(t *testing.T, ws *websocket.Conn) websocket.StatusCode {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for {
		if _, _, err := ws.Read(ctx); err != nil {
			if ctx.Err() != nil {
				t.Fatal("socket still open")
			}
			return websocket.CloseStatus(err)
		}
	}
}

func TestVoiceNeedsSessionAndOwnOrigin(t *testing.T) {
	a := newTestAPI(t)
	c := a.loggedIn()
	expect(t, a.do(a.client(), "GET", "/voice", ""), http.StatusUnauthorized, "unauthorized")
	expect(t, a.do(c, "GET", "/voice", ""), http.StatusForbidden, "forbidden_origin") // no Origin
	expect(t, a.do(c, "GET", "/voice", "", "Origin", "https://evil.example"), http.StatusForbidden, "forbidden_origin")
}

func TestVoiceBinaryEventsAndTextClose(t *testing.T) {
	a := newTestAPI(t)
	ws := a.dialVoice(a.loggedIn())
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := ws.Write(ctx, websocket.MessageBinary, []byte("{\"type\":\"ping\"}\n")); err != nil {
		t.Fatal(err)
	}
	if typ, got, err := ws.Read(ctx); err != nil || typ != websocket.MessageBinary || string(got) != "{\"type\":\"ping\"}\n" {
		t.Fatalf("echo = %v %q %v", typ, got, err)
	}
	// PROTOCOL.md 1.1: a text message closes the socket with 1003.
	if err := ws.Write(ctx, websocket.MessageText, []byte("hello")); err != nil {
		t.Fatal(err)
	}
	if status := closed(t, ws); status != websocket.StatusUnsupportedData {
		t.Fatalf("close status = %v, want 1003", status)
	}
}

func TestVoiceClosedOnLogout(t *testing.T) {
	a := newTestAPI(t)
	c := a.loggedIn()
	ws := a.dialVoice(c)
	expect(t, a.do(c, "POST", "/auth/logout", ""), http.StatusNoContent, "")
	// A clean close tells the dashboard not to reconnect, unlike a dropped network (1006).
	if status := closed(t, ws); status != websocket.StatusNormalClosure {
		t.Fatalf("close status = %v, want 1000", status)
	}
}

func TestVoiceClosedOnPasswordChange(t *testing.T) {
	a := newTestAPI(t)
	owner := a.loggedIn()
	other := a.client()
	expect(t, a.do(other, "POST", "/auth/login", `{"username":"bruce","password":"`+testPassword+`"}`), http.StatusOK, "")
	ws := a.dialVoice(other)
	expect(t, a.do(owner, "POST", "/auth/password", `{"currentPassword":"`+testPassword+`","newPassword":"another good password"}`), http.StatusNoContent, "")
	closed(t, ws)
}
