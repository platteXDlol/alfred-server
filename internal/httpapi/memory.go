package httpapi

import (
	"errors"
	"net/http"

	"github.com/platteXDlol/alfred-server/internal/memory"
)

// memoryFile reads the {file} path value; anything but user or memory is 404.
func memoryFile(w http.ResponseWriter, r *http.Request) (memory.File, bool) {
	f := memory.File(r.PathValue("file"))
	if f != memory.User && f != memory.Notes {
		writeNotFound(w)
		return "", false
	}
	return f, true
}

func (a *server) getMemoryFile(w http.ResponseWriter, r *http.Request) {
	f, ok := memoryFile(w, r)
	if !ok {
		return
	}
	d, err := a.memory.Get(r.Context(), f)
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (a *server) putMemoryFile(w http.ResponseWriter, r *http.Request) {
	f, ok := memoryFile(w, r)
	if !ok {
		return
	}
	var in struct{ Content *string }
	if !decodeJSON(w, r, &in) {
		return
	}
	if in.Content == nil {
		writeFieldErrors(w, map[string]string{"content": "Required."})
		return
	}
	d, err := a.memory.Put(r.Context(), f, *in.Content)
	if tl, ok := errors.AsType[*memory.TooLargeError](err); ok {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", tl.Error())
		return
	}
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}
