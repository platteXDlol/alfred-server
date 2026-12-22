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
	"github.com/platteXDlol/alfred-server/internal/configured"
	"github.com/platteXDlol/alfred-server/internal/conversations"
	"github.com/platteXDlol/alfred-server/internal/db"
	"github.com/platteXDlol/alfred-server/internal/device"
	"github.com/platteXDlol/alfred-server/internal/devicelink"
	"github.com/platteXDlol/alfred-server/internal/flashcards"
	"github.com/platteXDlol/alfred-server/internal/httpapi"
	"github.com/platteXDlol/alfred-server/internal/memory"
	"github.com/platteXDlol/alfred-server/internal/provider"
	"github.com/platteXDlol/alfred-server/internal/secretbox"
	"github.com/platteXDlol/alfred-server/internal/secretkey"
	"github.com/platteXDlol/alfred-server/internal/settings"
	"github.com/platteXDlol/alfred-server/internal/turn"
	"github.com/platteXDlol/alfred-server/internal/turns"
	"github.com/platteXDlol/alfred-server/internal/voices"
	"github.com/platteXDlol/alfred-server/internal/webui"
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
	devices := device.NewStore(database)
	providers := provider.NewStore(database, box)
	settingsStore := settings.NewStore(database, box)
	turnsStore := turns.NewStore(database)
	memoryStore := memory.NewStore(database)
	conversationStore := conversations.NewStore(database)
	voiceStore := voices.NewStore(database, dir)
	flashcardStore := flashcards.NewStore(database)
	quizzes := flashcards.NewQuizzes(flashcardStore) // one per server: the running quiz of each device
	link := devicelink.New(devices, func(ctx context.Context) (string, error) {
		st, err := settingsStore.Get(ctx)
		return st.AssistantName, err
	}, func(ctx context.Context, deviceID string) (turn.Models, error) {
		return configured.Load(ctx, settingsStore, providers, memoryStore, conversationStore, voiceStore, quizzes, deviceID)
	})
	link.OnTurn = func(deviceID string, r turn.Record) {
		// Own context: a turn cut off by barge-in is still stored.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := turnsStore.Add(ctx, deviceID, r); err != nil {
			slog.Warn("could not store the turn", "device", deviceID, "err", err)
		}
	}

	wyAddr := wyomingAddr(os.Getenv)
	// Idle devices keep their connection for hours; keepalive probes find peers that vanished
	// (30 s idle, then 3 probes 10 s apart: a dead device is dropped after about a minute).
	lc := net.ListenConfig{KeepAliveConfig: net.KeepAliveConfig{Enable: true, Idle: 30 * time.Second, Interval: 10 * time.Second, Count: 3}}
	wyLn, err := lc.Listen(ctx, "tcp", wyAddr)
	if err != nil {
		_ = ln.Close()
		return fmt.Errorf("listen on %s: %w", wyAddr, err)
	}
	slog.Info("alfred-server started", "version", version, "addr", ln.Addr().String(), "wyomingAddr", wyLn.Addr().String(), "dataDir", dir)

	// If either listener fails, the other stops too.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	linkErr := make(chan error, 1)
	go func() {
		err := link.Serve(ctx, wyLn)
		cancel()
		linkErr <- err
	}()
	api := httpapi.NewHandler(version, auth.New(database), providers, devices, settingsStore, turnsStore, memoryStore, conversationStore, voiceStore, flashcardStore, link)
	httpErr := serve(ctx, ln, webui.Handler(api, os.Getenv("ALFRED_WEB_DIR")))
	cancel()
	return errors.Join(httpErr, <-linkErr)
}

// wyomingAddr returns the device (Wyoming TCP) listen address from ALFRED_WYOMING_ADDR, default ":10700".
func wyomingAddr(getenv func(string) string) string {
	if addr := getenv("ALFRED_WYOMING_ADDR"); addr != "" {
		return addr
	}
	return ":10700"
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
		// Shutdown skips hijacked connections; deriving requests from ctx closes voice sockets too.
		BaseContext: func(net.Listener) context.Context { return ctx },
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
