// Command alfred-server runs the Alfred backend.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/platteXDlol/alfred-server/internal/auth"
	"github.com/platteXDlol/alfred-server/internal/db"
	"github.com/platteXDlol/alfred-server/internal/device"
	"github.com/platteXDlol/alfred-server/internal/httpapi"
	"github.com/platteXDlol/alfred-server/internal/provider"
	"github.com/platteXDlol/alfred-server/internal/secretbox"
	"github.com/platteXDlol/alfred-server/internal/secretkey"
	"github.com/platteXDlol/alfred-server/internal/settings"
)

// version is set at build time: -ldflags "-X main.version=1.2.3".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if len(os.Args) > 1 {
		if os.Args[1] != "reset-password" || len(os.Args) > 2 {
			fmt.Fprintln(os.Stderr, "usage: alfred-server [reset-password]")
			stop()
			os.Exit(2)
		}
		if err := resetPassword(ctx, os.Getenv, os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "reset-password:", err)
			stop()
			os.Exit(1)
		}
		return
	}

	if err := run(ctx); err != nil {
		slog.Error("alfred-server failed", "err", err)
		stop()
		os.Exit(1) // skips defers, so stop() is called explicitly above
	}
	slog.Info("alfred-server stopped")
}

// run opens the database and serves HTTP until ctx ends.
// It returns instead of exiting, so deferred cleanup (closing the database) always runs.
func run(ctx context.Context) error {
	dir := dataDir(os.Getenv)
	database, err := db.Open(ctx, dir)
	if err != nil {
		return err
	}
	defer func() { _ = database.Close() }()
	key, err := secretkey.Load(dir)
	if err != nil {
		return err
	}
	box, err := secretbox.New(key)
	if err != nil {
		return err
	}

	addr := httpAddr(os.Getenv)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", addr, err)
	}
	slog.Info("alfred-server started", "version", version, "addr", ln.Addr().String(), "dataDir", dir)
	return serve(ctx, ln, httpapi.NewHandler(version, auth.New(database), provider.NewStore(database, box), device.NewStore(database), settings.NewStore(database, box)))
}

// dataDir returns the directory for the database and other data from ALFRED_DATA_DIR, default "data".
func dataDir(getenv func(string) string) string {
	if dir := getenv("ALFRED_DATA_DIR"); dir != "" {
		return dir
	}
	return "data"
}

// httpAddr returns the HTTP listen address from ALFRED_HTTP_ADDR, default ":8080".
func httpAddr(getenv func(string) string) string {
	if addr := getenv("ALFRED_HTTP_ADDR"); addr != "" {
		return addr
	}
	return ":8080"
}

// serve answers HTTP requests on ln with h until ctx ends, then shuts down gracefully.
func serve(ctx context.Context, ln net.Listener, h http.Handler) error {
	srv := &http.Server{
		Handler: h,
		// No Read/WriteTimeout: they would cut streaming responses and the voice WebSocket.
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
