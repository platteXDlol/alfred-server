// Package devicelink accepts device connections over Wyoming TCP and the browser's voice
// WebSocket (PROTOCOL.md 1–4): alfred-hello / alfred-welcome, version and token check,
// and which devices are online.
package devicelink

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/platteXDlol/alfred-server/internal/device"
	"github.com/platteXDlol/alfred-server/internal/id"
	"github.com/platteXDlol/alfred-server/internal/turn"
	"github.com/platteXDlol/alfred-server/internal/wyoming"
)

// Devices is what the link needs from the device store.
type Devices interface {
	DeviceByToken(ctx context.Context, token string) (device.Device, error)
	Seen(ctx context.Context, deviceID string) error
}

// Server tracks one live connection per device.
type Server struct {
	devices       Devices
	assistantName func(context.Context) (string, error)
	models        func(ctx context.Context, deviceID string) (turn.Models, error) // loaded per turn, so settings apply at once
	protocol      string
	// OnTurn, if set before Serve, gets every finished turn's record (also cut-off ones).
	// It runs before the device's next turn can start: keep it short.
	OnTurn func(deviceID string, r turn.Record)

	maxFrame     int
	helloTimeout time.Duration
	writeTimeout time.Duration
	slots        chan struct{} // one per open connection, so a flood cannot exhaust memory
	maxRecording time.Duration // of one utterance; push-to-talk questions are short

	mu    sync.Mutex
	conns map[string]*conn // by device id, after welcome
	wg    sync.WaitGroup
}

// ProtocolVersion is the device protocol this server speaks (PROTOCOL.md 6). It has its
// own version, separate from the HTTP contract's (httpapi.ProtocolVersion).
const ProtocolVersion = "0.1.0"

// New returns a Server speaking ProtocolVersion. assistantName is read for each
// welcome, models for each voice turn.
func New(devices Devices, assistantName func(context.Context) (string, error), models func(ctx context.Context, deviceID string) (turn.Models, error)) *Server {
	return &Server{
		devices: devices, assistantName: assistantName, models: models, protocol: ProtocolVersion,
		maxRecording: time.Minute,
		maxFrame:     1 << 20, // audio chunks are ~3 KB; 1 MiB leaves room, bounds memory per client
		helloTimeout: 5 * time.Second,
		writeTimeout: 10 * time.Second,
		slots:        make(chan struct{}, 100),
		conns:        map[string]*conn{},
	}
}

// conn is one device connection; send is safe for concurrent use.
type conn struct {
	nc           net.Conn
	writeTimeout time.Duration
	browser      bool // owner's dashboard: authenticated by session, not by device token
	mu           sync.Mutex
}

func (c *conn) send(typ string, data any) error {
	ev, err := wyoming.New(typ, data)
	if err != nil {
		return err
	}
	return c.write(ev)
}

func (c *conn) write(ev wyoming.Event) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.nc.SetWriteDeadline(time.Now().Add(c.writeTimeout))
	return wyoming.Write(c.nc, ev)
}

// fail sends an error event (PROTOCOL.md 4.6) and closes the connection.
func (c *conn) fail(code, message string) {
	_ = c.send("error", map[string]string{"code": code, "message": message})
	_ = c.nc.Close()
}

// Serve accepts connections on ln until ctx ends, then closes them all and returns.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()
	for {
		nc, err := ln.Accept()
		if err != nil {
			s.wg.Wait()
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		c := &conn{nc: nc, writeTimeout: s.writeTimeout}
		if !s.takeSlot(c) {
			continue
		}
		s.wg.Go(func() { s.run(ctx, c) })
	}
}

// ServeBrowser speaks the device protocol on the dashboard's voice WebSocket (PROTOCOL.md 1.1)
// until the connection ends. The caller has checked the owner's session and closes the
// socket when it ends; when ctx ends (shutdown) the connection is closed.
func (s *Server) ServeBrowser(ctx context.Context, nc net.Conn) {
	c := &conn{nc: nc, writeTimeout: s.writeTimeout, browser: true}
	if s.takeSlot(c) {
		s.run(ctx, c)
	}
}

// takeSlot reserves room for c, or refuses it when the server is full.
func (s *Server) takeSlot(c *conn) bool {
	select {
	case s.slots <- struct{}{}:
		return true
	default:
		c.fail("too_many_connections", "The server has too many open connections. Try again later.")
		return false
	}
}

func (s *Server) run(ctx context.Context, c *conn) {
	defer func() { <-s.slots }()
	stop := context.AfterFunc(ctx, func() { _ = c.nc.Close() })
	defer stop()
	s.handle(ctx, c)
}

func (s *Server) handle(ctx context.Context, c *conn) {
	defer func() { _ = c.nc.Close() }()
	r := wyoming.NewReader(c.nc, s.maxFrame)

	_ = c.nc.SetReadDeadline(time.Now().Add(s.helloTimeout))
	ev, err := r.Read()
	if err != nil {
		s.readFailed(c, err)
		return
	}
	deviceID, ok := s.hello(ctx, c, ev)
	if !ok {
		return
	}
	defer s.goodbye(c, deviceID)

	_ = c.nc.SetReadDeadline(time.Time{}) // idle devices stay; TCP keepalive finds dead peers
	se := &session{s: s, c: c, deviceID: deviceID}
	defer se.stopTurn() // a device that leaves cancels its turn
	for {
		ev, err := r.Read()
		if err != nil {
			s.readFailed(c, err)
			return
		}
		se.event(ctx, ev)
	}
}

// hello checks the first event and answers alfred-welcome or error. On success the
// connection is registered and replaces an older one of the same device.
func (s *Server) hello(ctx context.Context, c *conn, ev wyoming.Event) (string, bool) {
	var hello struct {
		Token    string `json:"token"`
		Protocol string `json:"protocol"`
	}
	if ev.Type != "alfred-hello" {
		c.fail("unauthorized", "Send alfred-hello first.")
		return "", false
	}
	if err := ev.Decode(&hello); err != nil {
		c.fail("invalid_event", "alfred-hello data is not valid.")
		return "", false
	}
	if !compatible(hello.Protocol, s.protocol) {
		c.fail("unsupported_protocol", fmt.Sprintf("The server speaks protocol %s; this device speaks %q.", s.protocol, hello.Protocol))
		return "", false
	}
	if c.browser {
		return s.browserHello(ctx, c) // a token sent here is ignored (PROTOCOL.md 1.1)
	}
	d, err := s.devices.DeviceByToken(ctx, hello.Token)
	if errors.Is(err, device.ErrNotFound) {
		c.fail("unauthorized", "Unknown or revoked token. Pair the device again.")
		return "", false
	}
	name, nameErr := s.assistantName(ctx)
	if err != nil || nameErr != nil {
		slog.Error("device hello failed", "err", errors.Join(err, nameErr))
		c.fail("internal", "Something went wrong on the server.")
		return "", false
	}
	// Register before the welcome: once the device has it, it may reconnect at once, and that
	// newer connection must not be overwritten by this one registering late.
	s.mu.Lock()
	old := s.conns[d.ID]
	s.conns[d.ID] = c
	s.mu.Unlock()
	if old != nil {
		_ = old.nc.Close() // a reconnecting device must not be locked out by its own dead socket
	}
	// Before the welcome, so the dashboard never shows a connected device as never seen.
	s.seen(d.ID)
	// A failed send is not checked: the read loop then fails and goodbye unregisters.
	_ = c.send("alfred-welcome", map[string]string{"deviceId": d.ID, "protocol": s.protocol, "assistantName": name})
	slog.Info("device connected", "device", d.ID, "remote", c.nc.RemoteAddr().String())
	return d.ID, true
}

// browserHello welcomes the dashboard with a temporary id; browsers are not devices,
// so they are neither listed nor online nor seen.
func (s *Server) browserHello(ctx context.Context, c *conn) (string, bool) {
	name, err := s.assistantName(ctx)
	if err != nil {
		slog.Error("browser hello failed", "err", err)
		c.fail("internal", "Something went wrong on the server.")
		return "", false
	}
	browserID := id.New("brw")
	_ = c.send("alfred-welcome", map[string]string{"deviceId": browserID, "protocol": s.protocol, "assistantName": name})
	return browserID, true
}

func (s *Server) goodbye(c *conn, deviceID string) {
	if c.browser {
		return
	}
	s.mu.Lock()
	if s.conns[deviceID] == c {
		delete(s.conns, deviceID)
	}
	s.mu.Unlock()
	s.seen(deviceID)
	slog.Info("device disconnected", "device", deviceID)
}

// seen records lastSeenAt; it runs while the server may be shutting down, so it has its own context.
func (s *Server) seen(deviceID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.devices.Seen(ctx, deviceID); err != nil {
		slog.Error("record device seen", "device", deviceID, "err", err)
	}
}

// readFailed answers broken frames with an error event; a closed or silent peer just ends.
func (s *Server) readFailed(c *conn, err error) {
	switch {
	case errors.Is(err, wyoming.ErrTooLarge):
		c.fail("invalid_event", fmt.Sprintf("Event larger than %d bytes.", s.maxFrame))
	case errors.Is(err, wyoming.ErrMalformed):
		c.fail("invalid_event", "Not a valid Wyoming event.")
	case errors.Is(err, io.EOF), errors.Is(err, net.ErrClosed):
	default:
		var ne net.Error
		if !errors.As(err, &ne) || !ne.Timeout() {
			slog.Debug("device read failed", "err", err)
		}
	}
}

// Online reports whether the device has a live connection.
func (s *Server) Online(deviceID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conns[deviceID] != nil
}

// Disconnect closes the device's connection with error unauthorized (used when it is revoked).
func (s *Server) Disconnect(deviceID string) {
	s.mu.Lock()
	c := s.conns[deviceID]
	s.mu.Unlock()
	if c != nil {
		c.fail("unauthorized", "Token revoked.")
	}
}

// compatible reports whether a device protocol version works with the server's:
// same major, and while 0.x also the same minor (PROTOCOL.md 4.2, 6).
func compatible(device, server string) bool {
	d, ok1 := majorMinor(device)
	s, ok2 := majorMinor(server)
	return ok1 && ok2 && d[0] == s[0] && (s[0] != 0 || d[1] == s[1])
}

func majorMinor(v string) ([2]int, bool) {
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return [2]int{}, false
	}
	var out [2]int
	for i := range 3 {
		n, err := strconv.Atoi(parts[i])
		if err != nil || n < 0 {
			return [2]int{}, false
		}
		if i < 2 {
			out[i] = n
		}
	}
	return out, true
}
