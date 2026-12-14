package devicelink

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/platteXDlol/alfred-server/internal/device"
	"github.com/platteXDlol/alfred-server/internal/wyoming"
)

// fakeDevices knows one token per device and records Seen calls.
type fakeDevices struct {
	mu     sync.Mutex
	tokens map[string]string // token → device id
	seen   map[string]int
}

func (f *fakeDevices) DeviceByToken(_ context.Context, token string) (device.Device, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id, ok := f.tokens[token]; ok {
		return device.Device{ID: id}, nil
	}
	return device.Device{}, device.ErrNotFound
}

func (f *fakeDevices) Seen(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seen[id]++
	return nil
}

func (f *fakeDevices) seenCount(id string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.seen[id]
}

type harness struct {
	t       *testing.T
	srv     *Server
	devices *fakeDevices
	addr    string
	done    chan error
}

func start(t *testing.T, opts ...func(*Server)) *harness {
	t.Helper()
	devices := &fakeDevices{tokens: map[string]string{"tok-desk": "dev_desk", "tok-phone": "dev_phone"}, seen: map[string]int{}}
	srv := New(devices, func(context.Context) (string, error) { return "Jarvis", nil }, noModels, "0.1.0")
	for _, o := range opts {
		o(srv)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	h := &harness{t: t, srv: srv, devices: devices, addr: ln.Addr().String(), done: make(chan error, 1)}
	go func() { h.done <- srv.Serve(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		if err := <-h.done; err != nil {
			t.Errorf("Serve = %v", err)
		}
	})
	return h
}

type client struct {
	t    *testing.T
	conn net.Conn
	r    *wyoming.Reader
}

func (h *harness) dial() *client {
	h.t.Helper()
	conn, err := net.Dial("tcp", h.addr)
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { _ = conn.Close() })
	return &client{t: h.t, conn: conn, r: wyoming.NewReader(conn, 1<<20)}
}

func (c *client) send(typ string, data any) {
	c.t.Helper()
	ev, err := wyoming.New(typ, data)
	if err != nil {
		c.t.Fatal(err)
	}
	if err := wyoming.Write(c.conn, ev); err != nil {
		c.t.Fatal(err)
	}
}

func (c *client) hello(token, protocol string) {
	c.t.Helper()
	c.send("alfred-hello", map[string]any{"token": token, "protocol": protocol,
		"device": map[string]any{"type": "desktop", "capabilities": []string{"audio-in", "audio-out"}}})
}

// next reads one event; it fails the test after 2 s.
func (c *client) next() wyoming.Event {
	c.t.Helper()
	_ = c.conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	ev, err := c.r.Read()
	if err != nil {
		c.t.Fatalf("read: %v", err)
	}
	return ev
}

// expectError reads an error event with code, then expects the server to close.
func (c *client) expectError(code string) string {
	c.t.Helper()
	ev := c.next()
	var data struct{ Code, Message string }
	if err := ev.Decode(&data); err != nil || ev.Type != "error" || data.Code != code || data.Message == "" {
		c.t.Fatalf("got %s %s, want error %s", ev.Type, ev.Data, code)
	}
	c.expectClosed()
	return data.Message
}

func (c *client) expectClosed() {
	c.t.Helper()
	_ = c.conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := c.r.Read(); !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) && !isReset(err) {
		c.t.Fatalf("connection still open (read: %v)", err)
	}
}

func isReset(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && !op.Timeout()
}

func (c *client) welcome() string {
	c.t.Helper()
	ev := c.next()
	var data struct{ DeviceID, Protocol, AssistantName string }
	if err := ev.Decode(&data); err != nil || ev.Type != "alfred-welcome" {
		c.t.Fatalf("got %s %s, want alfred-welcome", ev.Type, ev.Data)
	}
	if data.Protocol != "0.1.0" || data.AssistantName != "Jarvis" {
		c.t.Fatalf("welcome = %+v", data)
	}
	return data.DeviceID
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting until %s", what)
}

func TestHelloWelcomeAndOnline(t *testing.T) {
	h := start(t)
	c := h.dial()
	c.hello("tok-desk", "0.1.0")
	if id := c.welcome(); id != "dev_desk" {
		t.Fatalf("deviceId = %q", id)
	}
	if n := h.devices.seenCount("dev_desk"); n != 1 {
		t.Fatalf("Seen called %d times before the welcome arrived, want 1", n)
	}
	if !h.srv.Online("dev_desk") || h.srv.Online("dev_phone") {
		t.Fatal("online state wrong after welcome")
	}
	// Unknown events are ignored (PROTOCOL.md 2); the connection stays.
	c.send("something-new", map[string]int{"x": 1})
	_ = c.conn.Close()
	eventually(t, "the device is offline", func() bool { return !h.srv.Online("dev_desk") })
	eventually(t, "lastSeenAt was set on connect and disconnect", func() bool { return h.devices.seenCount("dev_desk") == 2 })
}

func TestCompatibleVersions(t *testing.T) {
	h := start(t)
	for _, v := range []string{"0.1.0", "0.1.7"} {
		c := h.dial()
		c.hello("tok-desk", v)
		c.welcome()
	}
	for _, v := range []string{"0.2.0", "1.1.0", "0.0.9", "x"} {
		c := h.dial()
		c.hello("tok-desk", v)
		c.expectError("unsupported_protocol")
	}
}

// Acceptance (T7): a revoked or unknown token is refused at hello.
func TestRefusedHello(t *testing.T) {
	h := start(t)
	for _, token := range []string{"", "tok-revoked"} {
		c := h.dial()
		c.hello(token, "0.1.0")
		c.expectError("unauthorized")
	}
	c := h.dial()
	c.send("audio-start", map[string]int{"rate": 16000})
	c.expectError("unauthorized")
	if h.srv.Online("dev_desk") {
		t.Fatal("refused device is online")
	}
}

func TestHelloTimeout(t *testing.T) {
	h := start(t, func(s *Server) { s.helloTimeout = 50 * time.Millisecond })
	h.dial().expectClosed()
}

// Acceptance (T7): a malformed or oversized frame closes the connection with error; the server keeps running.
func TestBadFramesCloseOnlyThatConnection(t *testing.T) {
	h := start(t, func(s *Server) { s.maxFrame = 1024 })
	for _, frame := range []string{"not json\n", `{"type":"audio-chunk","payload_length":5000}` + "\n"} {
		c := h.dial()
		c.hello("tok-desk", "0.1.0")
		c.welcome()
		if _, err := c.conn.Write([]byte(frame)); err != nil {
			t.Fatal(err)
		}
		c.expectError("invalid_event")
	}
	// Also before hello.
	c := h.dial()
	_, _ = c.conn.Write([]byte("[]\n"))
	c.expectError("invalid_event")

	c = h.dial()
	c.hello("tok-phone", "0.1.0")
	c.welcome()
}

func TestNewConnectionReplacesOld(t *testing.T) {
	h := start(t)
	old := h.dial()
	old.hello("tok-desk", "0.1.0")
	old.welcome()
	fresh := h.dial()
	fresh.hello("tok-desk", "0.1.0")
	fresh.welcome()
	old.expectClosed()
	if !h.srv.Online("dev_desk") {
		t.Fatal("device offline after the old connection was replaced")
	}
}

func TestDisconnectOnRevoke(t *testing.T) {
	h := start(t)
	c := h.dial()
	c.hello("tok-desk", "0.1.0")
	c.welcome()
	h.srv.Disconnect("dev_desk")
	if msg := c.expectError("unauthorized"); msg != "Token revoked." {
		t.Fatalf("message = %q", msg)
	}
	eventually(t, "the device is offline", func() bool { return !h.srv.Online("dev_desk") })
	h.srv.Disconnect("dev_unknown") // no-op
}

func TestConnectionLimit(t *testing.T) {
	h := start(t, func(s *Server) { s.slots = make(chan struct{}, 1) })
	first := h.dial()
	first.hello("tok-desk", "0.1.0")
	first.welcome()
	h.dial().expectError("too_many_connections")
	_ = first.conn.Close()
	eventually(t, "a slot is free again", func() bool { return len(h.srv.slots) == 0 })
	c := h.dial()
	c.hello("tok-phone", "0.1.0")
	c.welcome()
}

func TestServeStopsAndClosesConnections(t *testing.T) {
	devices := &fakeDevices{tokens: map[string]string{"tok-desk": "dev_desk"}, seen: map[string]int{}}
	srv := New(devices, func(context.Context) (string, error) { return "Jarvis", nil }, noModels, "0.1.0")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()
	h := &harness{t: t, srv: srv, addr: ln.Addr().String()}
	c := h.dial()
	c.hello("tok-desk", "0.1.0")
	c.welcome()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not return")
	}
	c.expectClosed()
}
