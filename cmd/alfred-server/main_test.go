package main

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/platteXDlol/alfred-server/internal/httpapi"
	"github.com/platteXDlol/alfred-server/internal/wyoming"
)

func TestHTTPAddr(t *testing.T) {
	env := map[string]string{}
	getenv := func(k string) string { return env[k] }

	if got := httpAddr(getenv); got != ":8080" {
		t.Errorf("default = %q, want :8080", got)
	}
	env["ALFRED_HTTP_ADDR"] = "127.0.0.1:9000"
	if got := httpAddr(getenv); got != "127.0.0.1:9000" {
		t.Errorf("override = %q, want 127.0.0.1:9000", got)
	}
}

func TestWyomingAddr(t *testing.T) {
	env := map[string]string{}
	getenv := func(k string) string { return env[k] }

	if got := wyomingAddr(getenv); got != ":10700" {
		t.Errorf("default = %q, want :10700", got)
	}
	env["ALFRED_WYOMING_ADDR"] = "127.0.0.1:10701"
	if got := wyomingAddr(getenv); got != "127.0.0.1:10701" {
		t.Errorf("override = %q, want 127.0.0.1:10701", got)
	}
}

func TestDataDir(t *testing.T) {
	env := map[string]string{}
	getenv := func(k string) string { return env[k] }

	if got := dataDir(getenv); got != "data" {
		t.Errorf("default = %q, want data", got)
	}
	env["ALFRED_DATA_DIR"] = "/data"
	if got := dataDir(getenv); got != "/data" {
		t.Errorf("override = %q, want /data", got)
	}
}

func TestServeStopsCleanlyWhenContextEnds(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, ln, httpapi.NewHandler("test", nil, nil, nil, nil, nil, nil, nil, nil, nil, nil))
	}()

	res, err := http.Get("http://" + ln.Addr().String() + "/api/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("health status = %d, want 200", res.StatusCode)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve returned %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not stop after the context ended")
	}
}

// Shutdown does not wait for hijacked connections (the voice WebSocket); their request
// context must end with the server, so they close too.
func TestServeEndsHijackedConnections(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nc, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = nc.Close() }()
		<-r.Context().Done()
		close(ended)
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, ln, h) }()

	nc, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = nc.Close() }()
	if _, err := nc.Write([]byte("GET / HTTP/1.1\r\nHost: x\r\n\r\n")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond) // let the handler hijack
	cancel()
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Fatal("hijacked connection kept running after shutdown")
	}
	if err := <-done; err != nil {
		t.Fatalf("serve = %v", err)
	}
}

// Regression: devices speak device protocol 0.1.0 (PROTOCOL.md 6), which has its own
// version, separate from the HTTP contract's. run() once passed the contract version
// (0.3.x), so every device was refused with unsupported_protocol.
func TestRunAcceptsDeviceProtocol010(t *testing.T) {
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	wyAddr := free.Addr().String()
	_ = free.Close()
	t.Setenv("ALFRED_DATA_DIR", t.TempDir())
	t.Setenv("ALFRED_HTTP_ADDR", "127.0.0.1:0")
	t.Setenv("ALFRED_WYOMING_ADDR", wyAddr)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("run = %v", err)
		}
	}()

	var conn net.Conn
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if conn, err = net.Dial("tcp", wyAddr); err == nil || time.Now().After(deadline) {
			break
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	ev, _ := wyoming.New("alfred-hello", map[string]string{"token": "not-paired", "protocol": "0.1.0"})
	if err := wyoming.Write(conn, ev); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	got, err := wyoming.NewReader(conn, 1<<20).Read()
	if err != nil {
		t.Fatal(err)
	}
	var e struct{ Code, Message string }
	_ = got.Decode(&e)
	if got.Type != "error" || e.Code != "unauthorized" {
		t.Fatalf("hello with protocol 0.1.0 → %s %+v; want error unauthorized (version accepted, token unknown)", got.Type, e)
	}
}
