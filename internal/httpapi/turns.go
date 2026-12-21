package httpapi

import (
	"net/http"
	"strconv"
)

// listTurns returns the recent turns, newest first (contract: listTurns).
func (a *server) listTurns(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if q := r.URL.Query().Get("limit"); q != "" {
		n, err := strconv.Atoi(q)
		if err != nil || n < 1 || n > 200 {
			writeFieldErrors(w, map[string]string{"limit": "Must be a whole number from 1 to 200."})
			return
		}
		limit = n
	}
	list, err := a.turns.List(r.Context(), limit)
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}
