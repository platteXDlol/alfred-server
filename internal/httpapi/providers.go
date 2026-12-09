package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/platteXDlol/alfred-server/internal/provider"
)

func (a *server) listProviders(w http.ResponseWriter, r *http.Request) {
	list, err := a.providers.List(r.Context())
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *server) createProvider(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name    string  `json:"name"`
		Kind    string  `json:"kind"`
		BaseURL string  `json:"baseUrl"`
		APIKey  *string `json:"apiKey"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	fields := map[string]string{}
	checkProviderName(fields, in.Name)
	if k := provider.Kind(in.Kind); k != provider.OpenAI && k != provider.Anthropic {
		fields["kind"] = "Must be openai-compatible or anthropic-compatible."
	}
	if msg := provider.CheckBaseURL(in.BaseURL); msg != "" {
		fields["baseUrl"] = msg
	}
	if len(fields) > 0 {
		writeFieldErrors(w, fields)
		return
	}
	p, err := a.providers.Create(r.Context(), provider.Input{Name: in.Name, Kind: provider.Kind(in.Kind), BaseURL: in.BaseURL, APIKey: in.APIKey})
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func (a *server) updateProvider(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name    *string         `json:"name"`
		BaseURL *string         `json:"baseUrl"`
		APIKey  json.RawMessage `json:"apiKey"` // absent = keep, null = remove
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	patch := provider.Patch{Name: in.Name, BaseURL: in.BaseURL, SetAPIKey: in.APIKey != nil}
	fields := map[string]string{}
	if in.Name != nil {
		patch.Name = new(strings.TrimSpace(*in.Name))
		checkProviderName(fields, *patch.Name)
	}
	if in.BaseURL != nil {
		if msg := provider.CheckBaseURL(*in.BaseURL); msg != "" {
			fields["baseUrl"] = msg
		}
	}
	if patch.SetAPIKey && string(in.APIKey) != "null" {
		if err := json.Unmarshal(in.APIKey, &patch.APIKey); err != nil {
			fields["apiKey"] = "Must be a string or null."
		}
	}
	if len(fields) > 0 {
		writeFieldErrors(w, fields)
		return
	}
	if in.Name == nil && in.BaseURL == nil && !patch.SetAPIKey {
		writeError(w, http.StatusBadRequest, "invalid_input", "Send at least one field to change.")
		return
	}
	p, err := a.providers.Update(r.Context(), r.PathValue("id"), patch)
	if errors.Is(err, provider.ErrNotFound) {
		writeNotFound(w)
		return
	}
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// deleteProvider removes a provider.
// TODO(T10): answer 409 provider_in_use while settings still use the provider.
func (a *server) deleteProvider(w http.ResponseWriter, r *http.Request) {
	err := a.providers.Delete(r.Context(), r.PathValue("id"))
	if errors.Is(err, provider.ErrNotFound) {
		writeNotFound(w)
		return
	}
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *server) testProvider(w http.ResponseWriter, r *http.Request) {
	res, err := a.providers.Test(r.Context(), r.PathValue("id"))
	if errors.Is(err, provider.ErrNotFound) {
		writeNotFound(w)
		return
	}
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func checkProviderName(fields map[string]string, name string) {
	if n := utf8.RuneCountInString(name); n < 1 || n > 80 {
		fields["name"] = "Must be 1 to 80 characters."
	}
}
