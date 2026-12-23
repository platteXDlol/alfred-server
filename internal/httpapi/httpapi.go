// Package httpapi implements the HTTP API defined in alfred-protocol/openapi.yaml.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"

	"github.com/platteXDlol/alfred-server/internal/auth"
	"github.com/platteXDlol/alfred-server/internal/conversations"
	"github.com/platteXDlol/alfred-server/internal/device"
	"github.com/platteXDlol/alfred-server/internal/flashcards"
	"github.com/platteXDlol/alfred-server/internal/memory"
	"github.com/platteXDlol/alfred-server/internal/provider"
	"github.com/platteXDlol/alfred-server/internal/settings"
	"github.com/platteXDlol/alfred-server/internal/turns"
	"github.com/platteXDlol/alfred-server/internal/voices"
)

// ProtocolVersion is the alfred-protocol version this server implements.
const ProtocolVersion = "0.10.1"

// maxBodyBytes caps request bodies; it also keeps huge passwords from tying up argon2.
const maxBodyBytes = 64 << 10

type server struct {
	auth          *auth.Service
	limiter       *auth.Limiter
	providers     *provider.Store
	devices       *device.Store
	settings      *settings.Store
	turns         *turns.Store
	memory        *memory.Store
	conversations *conversations.Store
	voices        *voices.Store
	flashcards    *flashcards.Store
	presence      Presence
}

// Presence is the live state of device connections (devicelink.Server).
type Presence interface {
	Online(deviceID string) bool
	Disconnect(deviceID string) // closes the device's connection, e.g. after revoking it
	// ServeBrowser speaks the device protocol on the voice WebSocket until it ends or ctx ends.
	ServeBrowser(ctx context.Context, nc net.Conn)
}

// NewHandler returns the router for all /api/v1 endpoints.
// Routes registered with private need a session (contract default); public ones do not.
func NewHandler(version string, authService *auth.Service, providers *provider.Store, devices *device.Store, settingsStore *settings.Store, turnsStore *turns.Store, memoryStore *memory.Store, conversationStore *conversations.Store, voiceStore *voices.Store, flashcardStore *flashcards.Store, presence Presence) http.Handler {
	a := &server{auth: authService, limiter: auth.NewLimiter(), providers: providers, devices: devices, settings: settingsStore, turns: turnsStore, memory: memoryStore, conversations: conversationStore, voices: voiceStore, flashcards: flashcardStore, presence: presence}
	mux := http.NewServeMux()
	public := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, h) }
	private := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, a.requireSession(h)) }

	public("GET /api/v1/health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, health{Status: "ok", Version: version, ProtocolVersion: ProtocolVersion})
	})
	public("GET /api/v1/setup", a.getSetup)
	public("POST /api/v1/setup", a.postSetup)
	public("POST /api/v1/auth/login", a.login)
	private("POST /api/v1/auth/logout", a.logout)
	private("GET /api/v1/auth/me", a.me)
	private("POST /api/v1/auth/password", a.changePassword)
	private("GET /api/v1/providers", a.listProviders)
	private("POST /api/v1/providers", a.createProvider)
	private("PATCH /api/v1/providers/{id}", a.updateProvider)
	private("DELETE /api/v1/providers/{id}", a.deleteProvider)
	private("POST /api/v1/providers/{id}/test", a.testProvider)
	private("GET /api/v1/rooms", a.listRooms)
	private("POST /api/v1/rooms", a.createRoom)
	private("PATCH /api/v1/rooms/{id}", a.updateRoom)
	private("DELETE /api/v1/rooms/{id}", a.deleteRoom)
	private("GET /api/v1/devices", a.listDevices)
	private("POST /api/v1/devices/pairing-codes", a.createPairingCode)
	public("POST /api/v1/devices/pair", a.pairDevice)
	private("PATCH /api/v1/devices/{id}", a.updateDevice)
	private("DELETE /api/v1/devices/{id}", a.revokeDevice)
	private("GET /api/v1/settings", a.getSettings)
	private("PATCH /api/v1/settings", a.updateSettings)
	private("POST /api/v1/settings/home-assistant/test", a.testHomeAssistant)
	private("POST /api/v1/settings/search/test", a.testSearch)
	private("GET /api/v1/memory/export", a.exportMemory)
	private("GET /api/v1/memory/{file}", a.getMemoryFile)
	private("PUT /api/v1/memory/{file}", a.putMemoryFile)
	private("DELETE /api/v1/sessions", a.deleteSessions)
	private("GET /api/v1/turns", a.listTurns)
	private("GET /api/v1/voice", a.voice)
	private("GET /api/v1/voices", a.listVoices)
	private("POST /api/v1/voices", a.uploadVoice)
	private("PATCH /api/v1/voices/{id}", a.updateVoice)
	private("DELETE /api/v1/voices/{id}", a.deleteVoice)
	private("GET /api/v1/voices/{id}/audio", a.voiceAudio)
	private("GET /api/v1/personalities", a.listPersonalities)
	private("POST /api/v1/personalities", a.createPersonality)
	private("PATCH /api/v1/personalities/{id}", a.updatePersonality)
	private("DELETE /api/v1/personalities/{id}", a.deletePersonality)
	private("GET /api/v1/decks", a.listDecks)
	private("POST /api/v1/decks", a.createDeck)
	private("PATCH /api/v1/decks/{id}", a.updateDeck)
	private("DELETE /api/v1/decks/{id}", a.deleteDeck)
	private("GET /api/v1/decks/{id}/cards", a.listCards)
	private("POST /api/v1/decks/{id}/cards", a.createCard)
	private("PATCH /api/v1/decks/{id}/cards/{cardId}", a.updateCard)
	private("DELETE /api/v1/decks/{id}/cards/{cardId}", a.deleteCard)
	private("POST /api/v1/decks/{id}/import", a.importCards)
	return mux
}

type health struct {
	Status          string `json:"status"`
	Version         string `json:"version"`
	ProtocolVersion string `json:"protocolVersion"`
}

// apiError is the contract's Error schema.
type apiError struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		// Headers are already sent; all we can do is log.
		slog.Error("write JSON response", "err", err)
	}
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, apiError{Code: code, Message: message})
}

func writeNotFound(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, "not_found", "No such resource.")
}

func writeFieldErrors(w http.ResponseWriter, fields map[string]string) {
	writeJSON(w, http.StatusBadRequest, apiError{Code: "invalid_input", Message: "Some fields are invalid.", Fields: fields})
}

// writeInternal logs err and answers 500 without details.
func writeInternal(w http.ResponseWriter, r *http.Request, err error) {
	slog.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	writeError(w, http.StatusInternalServerError, "internal", "Something went wrong on the server.")
}

// decodeJSON reads the JSON body into v; on failure it answers 400 and returns false.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(v)
	if err == nil {
		return true
	}
	if _, tooBig := errors.AsType[*http.MaxBytesError](err); tooBig {
		writeError(w, http.StatusBadRequest, "invalid_input", "Request body is too large.")
		return false
	}
	writeError(w, http.StatusBadRequest, "invalid_input", "Request body must be a JSON object as described in the API.")
	return false
}
