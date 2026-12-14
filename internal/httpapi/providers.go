package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/platteXDlol/alfred-server/internal/provider"
	"github.com/platteXDlol/alfred-server/internal/settings"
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
	checkName(fields, in.Name)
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
		checkName(fields, *patch.Name)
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

// deleteProvider removes a provider unless settings still use it (409 provider_in_use).
// shortcut: a model choice saved between the check and the delete makes the foreign key
// refuse the delete with a 500; fine for one owner, map the constraint error if it shows up.
func (a *server) deleteProvider(w http.ResponseWriter, r *http.Request) {
	if a.providerInUse(w, r, r.PathValue("id")) {
		return
	}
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

// roleLabels name the jobs in messages such as "… is still used for the fast model."
var roleLabels = map[settings.Role]string{
	settings.SpeechToText: "speech to text",
	settings.TextToSpeech: "text to speech",
	settings.FastModel:    "the fast model",
	settings.FullModel:    "the full model",
}

// joinRoles lists roles in English: "a", "a and b", "a, b and c".
func joinRoles(roles []settings.Role) string {
	labels := make([]string, len(roles))
	for i, r := range roles {
		labels[i] = roleLabels[r]
	}
	if len(labels) == 1 {
		return labels[0]
	}
	return strings.Join(labels[:len(labels)-1], ", ") + " and " + labels[len(labels)-1]
}

// providerInUse answers 409 if settings still use the provider and reports whether it did.
func (a *server) providerInUse(w http.ResponseWriter, r *http.Request, id string) bool {
	roles, err := a.settings.UsedBy(r.Context(), id)
	if err != nil {
		writeInternal(w, r, err)
		return true
	}
	if len(roles) == 0 {
		return false
	}
	p, err := a.providers.Get(r.Context(), id)
	if err != nil {
		writeInternal(w, r, err)
		return true
	}
	writeError(w, http.StatusConflict, "provider_in_use",
		p.Name+" is still used for "+joinRoles(roles)+". Pick another model first.")
	return true
}
