package devicelink

import (
	"context"
	"net"
	"strings"
	"testing"

	"github.com/platteXDlol/alfred-server/internal/wyoming"
)

// dialBrowser connects like the voice WebSocket does: the owner is already logged in.
func (h *harness) dialBrowser(ctx context.Context) *client {
	h.t.Helper()
	// A TCP pair, not net.Pipe: like a WebSocket it buffers, so both sides may write at once.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	dev, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		h.t.Fatal(err)
	}
	srv, err := ln.Accept()
	if err != nil {
		h.t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		h.srv.ServeBrowser(ctx, srv)
		close(done)
	}()
	h.t.Cleanup(func() {
		_ = dev.Close()
		<-done
	})
	return &client{t: h.t, conn: dev, r: wyoming.NewReader(dev, 1<<20)}
}

func (c *client) browserHello(token string) {
	c.t.Helper()
	c.send("alfred-hello", map[string]any{"token": token, "protocol": "0.1.0",
		"device": map[string]any{"type": "browser", "capabilities": []string{"audio-in", "audio-out"}}})
}

func TestBrowserHelloAndTurn(t *testing.T) {
	h := start(t, withModels(&fakeModels{}))
	c := h.dialBrowser(context.Background())
	c.browserHello("") // PROTOCOL.md 1.1: no token, the session cookie was checked on upgrade
	id := c.welcome()
	if !strings.HasPrefix(id, "brw_") {
		t.Fatalf("deviceId = %q", id)
	}
	if h.srv.Online(id) {
		t.Error("a browser shows up as an online device")
	}
	c.record(true)
	if got := c.types("state idle"); got[len(got)-2] != "audio-stop" {
		t.Fatalf("turn events = %v", got)
	}
	if n := h.devices.seenCount(id); n != 0 {
		t.Errorf("Seen called %d times for a browser", n)
	}
}

// A token on the WebSocket is ignored: the browser never becomes that device.
func TestBrowserIgnoresToken(t *testing.T) {
	h := start(t)
	c := h.dialBrowser(context.Background())
	c.browserHello("tok-desk")
	if id := c.welcome(); id == "dev_desk" || h.srv.Online("dev_desk") {
		t.Fatalf("browser became dev_desk: %s", id)
	}
}

func TestBrowserVersionCheck(t *testing.T) {
	h := start(t)
	c := h.dialBrowser(context.Background())
	c.send("alfred-hello", map[string]any{"protocol": "0.2.0", "device": map[string]any{"type": "browser"}})
	c.expectError("unsupported_protocol")
}

// Logout or password change cancels ctx (PROTOCOL.md 1.1: the server closes the socket).
func TestBrowserClosedWhenContextEnds(t *testing.T) {
	h := start(t)
	ctx, cancel := context.WithCancel(context.Background())
	c := h.dialBrowser(ctx)
	c.browserHello("")
	c.welcome()
	cancel()
	c.expectClosed()
}

// Browsers share the connection limit with devices.
func TestBrowserCountsAgainstLimit(t *testing.T) {
	h := start(t, func(s *Server) { s.slots = make(chan struct{}, 1) })
	d := h.dial()
	d.hello("tok-desk", "0.1.0")
	d.welcome()
	c := h.dialBrowser(context.Background())
	c.expectError("too_many_connections")
}
