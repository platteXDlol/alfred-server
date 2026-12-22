package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/platteXDlol/alfred-server/internal/settings"
)

func (a *server) listPersonalities(w http.ResponseWriter, r *http.Request) {
	list, err := a.settings.Personalities(r.Context())
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// personalityInput trims name and text and checks them; nil means "not sent".
func personalityInput(w http.ResponseWriter, r *http.Request, create bool) (name, text *string, ok bool) {
	var in struct {
		Name *string `json:"name"`
		Text *string `json:"text"`
	}
	if !decodeJSON(w, r, &in) {
		return nil, nil, false
	}
	if !create && in.Name == nil && in.Text == nil {
		writeError(w, http.StatusBadRequest, "invalid_input", "Send at least one field to change.")
		return nil, nil, false
	}
	fields := map[string]string{}
	for _, f := range []struct {
		key string
		val *string
		max int
	}{{"name", in.Name, 40}, {"text", in.Text, 2000}} {
		if f.val == nil && !create {
			continue
		}
		if f.val != nil {
			*f.val = strings.TrimSpace(*f.val)
		}
		if f.val == nil || *f.val == "" || utf8.RuneCountInString(*f.val) > f.max {
			fields[f.key] = "Must be 1 to " + strconv.Itoa(f.max) + " characters."
		}
	}
	if len(fields) > 0 {
		writeFieldErrors(w, fields)
		return nil, nil, false
	}
	return in.Name, in.Text, true
}

func (a *server) createPersonality(w http.ResponseWriter, r *http.Request) {
	name, text, ok := personalityInput(w, r, true)
	if !ok {
		return
	}
	p, err := a.settings.CreatePersonality(r.Context(), *name, *text)
	a.writePersonality(w, r, http.StatusCreated, p, err)
}

func (a *server) updatePersonality(w http.ResponseWriter, r *http.Request) {
	name, text, ok := personalityInput(w, r, false)
	if !ok {
		return
	}
	p, err := a.settings.UpdatePersonality(r.Context(), r.PathValue("id"), name, text)
	a.writePersonality(w, r, http.StatusOK, p, err)
}

func (a *server) writePersonality(w http.ResponseWriter, r *http.Request, status int, p settings.Personality, err error) {
	switch {
	case errors.Is(err, settings.ErrNameTaken):
		writeJSON(w, http.StatusConflict, map[string]any{"code": "name_taken", "message": "A personality with this name already exists.",
			"fields": map[string]string{"name": "Choose another name."}})
	case errors.Is(err, settings.ErrPersonalityNotFound):
		writeNotFound(w)
	case err != nil:
		writeInternal(w, r, err)
	default:
		writeJSON(w, status, p)
	}
}

func (a *server) deletePersonality(w http.ResponseWriter, r *http.Request) {
	err := a.settings.DeletePersonality(r.Context(), r.PathValue("id"))
	if errors.Is(err, settings.ErrPersonalityNotFound) {
		writeNotFound(w)
		return
	}
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
