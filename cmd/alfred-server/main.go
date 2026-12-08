// Command alfred-server runs the Alfred backend.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/platteXDlol/alfred-server/internal/httpapi"
)

// version is set at build time: -ldflags "-X main.version=1.2.3".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	addr := httpAddr(os.Getenv)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		slog.Error("listen", "addr", addr, "err", err)
		os.Exit(1)
	}
	slog.Info("alfred-server started", "version", version, "addr", ln.Addr().String())
	if err := serve(ctx, ln, version); err != nil {
		slog.Error("server stopped", "err", err)
		os.Exit(1)
	}
	slog.Info("alfred-server stopped")
}

// httpAddr returns the HTTP listen address from ALFRED_HTTP_ADDR, default ":8080".
func httpAddr(getenv func(string) string) string {
	if addr := getenv("ALFRED_HTTP_ADDR"); addr != "" {
		return addr
	}
	return ":8080"
}

// serve answers HTTP requests on ln until ctx ends, then shuts down gracefully.
func serve(ctx context.Context, ln net.Listener, version string) error {
	srv := &http.Server{
		Handler: httpapi.NewHandler(version),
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
