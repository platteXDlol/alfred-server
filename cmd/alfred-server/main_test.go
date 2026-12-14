package main

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/platteXDlol/alfred-server/internal/httpapi"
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
	go func() { done <- serve(ctx, ln, httpapi.NewHandler("test", nil, nil, nil, nil, nil)) }()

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
