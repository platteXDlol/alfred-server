// Package httpapi implements the HTTP API defined in alfred-protocol/openapi.yaml.
package httpapi

import (
	"encoding/json"
	"log/slog"
	"net/http"
)

// ProtocolVersion is the alfred-protocol version this server implements.
const ProtocolVersion = "0.1.0"

// NewHandler returns the router for all /api/v1 endpoints.
func NewHandler(version string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, health{Status: "ok", Version: version, ProtocolVersion: ProtocolVersion})
	})
	return mux
}

type health struct {
	Status          string `json:"status"`
	Version         string `json:"version"`
	ProtocolVersion string `json:"protocolVersion"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		// Headers are already sent; all we can do is log.
		slog.Error("write JSON response", "err", err)
	}
}
