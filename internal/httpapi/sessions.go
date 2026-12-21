package httpapi

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"

	"github.com/platteXDlol/alfred-server/internal/conversations"
	"github.com/platteXDlol/alfred-server/internal/memory"
)

// deleteSessions deletes all conversations and voice turns; memory files stay.
func (a *server) deleteSessions(w http.ResponseWriter, r *http.Request) {
	if err := a.conversations.DeleteAll(r.Context()); err != nil {
		writeInternal(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// exportMemory sends a zip with USER.md, MEMORY.md and conversations.json. It is built in
// memory first, so a failure is a clean 500 instead of a broken download.
func (a *server) exportMemory(w http.ResponseWriter, r *http.Request) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name string, content []byte) error {
		f, err := zw.Create(name)
		if err == nil {
			_, err = f.Write(content)
		}
		return err
	}
	for _, f := range []memory.File{memory.User, memory.Notes} {
		d, err := a.memory.Get(r.Context(), f)
		if err == nil {
			err = add(f.Name(), []byte(d.Content))
		}
		if err != nil {
			writeInternal(w, r, err)
			return
		}
	}
	all, err := a.conversations.All(r.Context())
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	if all == nil {
		all = []conversations.Conversation{} // [] instead of null
	}
	b, err := json.MarshalIndent(all, "", "  ")
	if err == nil {
		err = add("conversations.json", b)
	}
	if err == nil {
		err = zw.Close()
	}
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="alfred-memory.zip"`)
	_, _ = w.Write(buf.Bytes())
}
