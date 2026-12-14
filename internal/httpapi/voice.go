package httpapi

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/coder/websocket"
)

// maxVoiceMessage matches the Wyoming TCP frame limit (devicelink); audio chunks are ~3 KB.
const maxVoiceMessage = 1 << 20

// voice upgrades to the browser's push-to-talk WebSocket (PROTOCOL.md 1.1). The session was
// checked by requireSession; the socket closes when that session ends.
func (a *server) voice(w http.ResponseWriter, r *http.Request) {
	// Same host only, against cross-site WebSocket hijacking; the browser always sends Origin.
	// Behind a reverse proxy this needs the original Host header (the default in Traefik and Caddy).
	origin := r.Header.Get("Origin")
	if u, err := url.Parse(origin); origin == "" || err != nil || !strings.EqualFold(u.Host, r.Host) {
		writeError(w, http.StatusForbidden, "forbidden_origin", "Origin "+origin+" is not allowed.")
		return
	}
	ctx, stop := a.auth.SessionContext(r.Context(), currentSession(r).token)
	defer stop()
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return // Accept has answered the request
	}
	defer func() { _ = ws.CloseNow() }()
	ws.SetReadLimit(maxVoiceMessage)
	// One binary message per Wyoming event; a text message closes with 1003.
	a.presence.ServeBrowser(ctx, websocket.NetConn(ctx, ws, websocket.MessageBinary))
}
