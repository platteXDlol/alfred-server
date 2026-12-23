package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/platteXDlol/alfred-server/internal/homeassistant"
	"github.com/platteXDlol/alfred-server/internal/provider"
	"github.com/platteXDlol/alfred-server/internal/search"
	"github.com/platteXDlol/alfred-server/internal/settings"
	"github.com/platteXDlol/alfred-server/internal/voices"
	"github.com/platteXDlol/alfred-server/internal/weather"
)

func (a *server) getSettings(w http.ResponseWriter, r *http.Request) {
	st, err := a.settings.Get(r.Context())
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// languageCode is ISO 639-1 (contract: Settings.language).
var languageCode = regexp.MustCompile(`^[a-z]{2}$`)

// updateSettings changes only the fields sent. Nested field errors use dotted keys
// (homeAssistant.url, models.fastModel), which the dashboard shows at the field.
func (a *server) updateSettings(w http.ResponseWriter, r *http.Request) {
	var in struct {
		AssistantName *string                    `json:"assistantName"`
		FormOfAddress *string                    `json:"formOfAddress"`
		Language      json.RawMessage            `json:"language"`
		MemorySize    json.RawMessage            `json:"memorySize"`
		SessionIdle   json.RawMessage            `json:"sessionIdleMinutes"`
		Personality   json.RawMessage            `json:"personality"`
		Weather       json.RawMessage            `json:"weatherLocation"`
		Models        map[string]json.RawMessage `json:"models"`
		HomeAssistant map[string]json.RawMessage `json:"homeAssistant"`
		Search        map[string]json.RawMessage `json:"search"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	fields := map[string]string{}
	p := settings.Patch{
		HAURL:        urlField(fields, "homeAssistant.url", in.HomeAssistant["url"]),
		HAToken:      nullable(fields, "homeAssistant.token", in.HomeAssistant["token"]),
		SearchKind:   nullable(fields, "search.kind", in.Search["kind"]),
		SearchURL:    urlField(fields, "search.url", in.Search["url"]),
		SearchAPIKey: nullable(fields, "search.apiKey", in.Search["apiKey"]),
		Language:     nullable(fields, "language", in.Language),
		Models:       a.modelChoices(r, fields, in.Models),
	}
	for name, dst := range map[string]**bool{"fastModelAnswers": &p.FastModelAnswers, "fullModelThinking": &p.FullModelThinking} {
		if raw, ok := in.Models[name]; ok && (json.Unmarshal(raw, dst) != nil || *dst == nil) {
			fields["models."+name] = "Must be true or false."
		}
	}
	if in.AssistantName != nil {
		p.AssistantName = new(strings.TrimSpace(*in.AssistantName))
		if n := utf8.RuneCountInString(*p.AssistantName); n < 1 || n > 40 {
			fields["assistantName"] = "Must be 1 to 40 characters."
		}
	}
	if in.FormOfAddress != nil {
		p.FormOfAddress = new(strings.TrimSpace(*in.FormOfAddress))
		if utf8.RuneCountInString(*p.FormOfAddress) > 40 {
			fields["formOfAddress"] = "Must be at most 40 characters."
		}
	}
	// Alfred adds /api/mcp itself; a pasted endpoint URL would end in a confusing 404.
	if u := p.HAURL.Value; u != nil && fields["homeAssistant.url"] == "" {
		if parsed, err := url.Parse(*u); err == nil && strings.Contains(parsed.Path+"/", "/api/") {
			fields["homeAssistant.url"] = "Enter the address of Home Assistant without /api/…, e.g. http://192.168.1.29:8123."
		}
	}
	if l := p.Language.Value; l != nil && !languageCode.MatchString(*l) {
		fields["language"] = "Use a two-letter language code like de or en, or null for the user's language."
	}
	if in.MemorySize != nil {
		if json.Unmarshal(in.MemorySize, &p.MemorySize) != nil || p.MemorySize == nil ||
			(*p.MemorySize != "small" && *p.MemorySize != "medium" && *p.MemorySize != "large") {
			fields["memorySize"] = "Must be small, medium or large."
		}
	}
	if in.SessionIdle != nil {
		if json.Unmarshal(in.SessionIdle, &p.SessionIdleMinutes) != nil || p.SessionIdleMinutes == nil ||
			*p.SessionIdleMinutes < 1 || *p.SessionIdleMinutes > 120 {
			fields["sessionIdleMinutes"] = "Must be a whole number of minutes from 1 to 120."
		}
	}
	if in.Personality != nil {
		personality(fields, in.Personality, &p)
	}
	if k := p.SearchKind.Value; k != nil && *k != "searxng" && *k != "brave" && *k != "tavily" {
		fields["search.kind"] = "Must be searxng, brave, tavily or null."
	}
	// Geocoding goes out to Open-Meteo, so only once everything else is valid.
	if in.Weather != nil && len(fields) == 0 {
		a.weatherLocation(r.Context(), fields, in.Weather, &p)
	}
	if len(fields) > 0 {
		writeFieldErrors(w, fields)
		return
	}
	if p.AssistantName == nil && p.FormOfAddress == nil && len(p.Models) == 0 && p.FastModelAnswers == nil && p.FullModelThinking == nil && p.MemorySize == nil && p.SessionIdleMinutes == nil && p.PersonalityPreset == nil && !p.PersonalityID.Set && !p.WeatherSet && !p.Language.Set && !p.HAURL.Set && !p.HAToken.Set &&
		!p.SearchKind.Set && !p.SearchURL.Set && !p.SearchAPIKey.Set {
		writeError(w, http.StatusBadRequest, "invalid_input", "Send at least one field to change.")
		return
	}
	st, err := a.settings.Update(r.Context(), p)
	// A provider deleted between the check above and the update.
	if errors.Is(err, settings.ErrPersonalityMissing) {
		writeFieldErrors(w, map[string]string{"personality.customId": "Choose one of your saved personalities."})
		return
	}
	if unknown, ok := errors.AsType[*settings.UnknownProviderError](err); ok {
		for _, role := range unknown.Roles {
			fields["models."+string(role)] = "No such provider."
		}
		writeFieldErrors(w, fields)
		return
	}
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// personality reads the PersonalitySettingPatch; whether custom has an existing choice is checked by the store.
func personality(fields map[string]string, raw json.RawMessage, p *settings.Patch) {
	var in map[string]json.RawMessage
	if json.Unmarshal(raw, &in) != nil || len(in) == 0 {
		fields["personality"] = "Must be an object with preset and/or customId."
		return
	}
	if raw, ok := in["preset"]; ok {
		if json.Unmarshal(raw, &p.PersonalityPreset) != nil || p.PersonalityPreset == nil ||
			!slices.Contains([]string{"butler", "friendly", "brief", "custom"}, *p.PersonalityPreset) {
			fields["personality.preset"] = "Must be butler, friendly, brief or custom."
		}
	}
	p.PersonalityID = nullable(fields, "personality.customId", in["customId"])
}

// weatherLocation geocodes the place name with Open-Meteo; null clears the location.
func (a *server) weatherLocation(ctx context.Context, fields map[string]string, raw json.RawMessage, p *settings.Patch) {
	f := nullable(fields, "weatherLocation", raw)
	if fields["weatherLocation"] != "" {
		return
	}
	p.WeatherSet = true
	if f.Value == nil {
		return
	}
	name := strings.TrimSpace(*f.Value)
	if name == "" || utf8.RuneCountInString(name) > 100 {
		fields["weatherLocation"] = "Enter a place name of 1 to 100 characters, or null to clear it."
		return
	}
	gctx, cancel := context.WithTimeout(ctx, weather.SaveTimeout)
	defer cancel()
	l, err := weather.Geocode(gctx, weather.GeocodingURL, name)
	switch {
	case errors.Is(err, weather.ErrUnknownPlace):
		fields["weatherLocation"] = "No place found with this name. Try the nearest town."
	case err != nil:
		fields["weatherLocation"] = "Could not look up the place: " + err.Error()
	default:
		p.WeatherLocation = &l
	}
}

// testResult is the contract's TestResult.
type testResult struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

// testHomeAssistant connects to the saved Home Assistant; failures are ok=false with a message.
func (a *server) testHomeAssistant(w http.ResponseWriter, r *http.Request) {
	c, err := a.settings.HomeAssistant(r.Context())
	if errors.Is(err, settings.ErrSecretUnreadable) {
		writeJSON(w, http.StatusOK, testResult{Message: "The stored Home Assistant token cannot be decrypted (was secret.key replaced?). Please enter the token again."})
		return
	}
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), homeassistant.TestTimeout)
	defer cancel()
	msg, err := homeassistant.Test(ctx, c.URL, c.Token)
	if err != nil {
		writeJSON(w, http.StatusOK, testResult{Message: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, testResult{OK: true, Message: msg})
}

// modelChoices validates the models object; unknown jobs are ignored like unknown fields.
func (a *server) modelChoices(r *http.Request, fields map[string]string, raw map[string]json.RawMessage) map[settings.Role]*settings.ModelRef {
	models := map[settings.Role]*settings.ModelRef{}
	for _, role := range settings.Roles {
		msg, ok := raw[string(role)]
		if !ok {
			continue
		}
		key := "models." + string(role)
		if string(msg) == "null" {
			models[role] = nil
			continue
		}
		var ref settings.ModelRef
		if err := json.Unmarshal(msg, &ref); err != nil {
			fields[key] = "Must be an object with providerId and model, or null."
			continue
		}
		ref.Model = strings.TrimSpace(ref.Model)
		switch _, err := a.providers.Get(r.Context(), ref.ProviderID); {
		case errors.Is(err, provider.ErrNotFound):
			fields[key] = "No such provider."
		case err != nil:
			fields[key] = "Could not check the provider. Try again."
		case ref.Model == "":
			fields[key] = "Choose a model."
		case ref.Voice != "" && role != settings.TextToSpeech:
			fields[key] = "Only text to speech has a voice."
		case ref.CustomVoiceID != "" && role != settings.TextToSpeech:
			fields[key] = "Only text to speech has a custom voice."
		case ref.CustomVoiceID != "" && ref.Voice != "":
			fields[key] = "Choose either a voice or a custom voice."
		case ref.ContextTokens != 0 && role != settings.FastModel && role != settings.FullModel:
			fields[key] = "Only the fast and the full model have a context size."
		case ref.ContextTokens != 0 && (ref.ContextTokens < 512 || ref.ContextTokens > 2000000):
			fields[key] = "The context size must be 512 to 2000000 tokens, or empty to detect it."
		}
		if ref.CustomVoiceID != "" && fields[key] == "" {
			// shortcut: a voice deleted between this check and the update gives a 500 (FK), rare enough to accept.
			switch _, err := a.voices.Get(r.Context(), ref.CustomVoiceID); {
			case errors.Is(err, voices.ErrNotFound):
				fields[key] = "No such custom voice."
			case err != nil:
				fields[key] = "Could not check the custom voice. Try again."
			}
		}
		models[role] = &ref
	}
	return models
}

// nullable reads an optional string that may be null: absent keeps, null clears.
func nullable(fields map[string]string, key string, raw json.RawMessage) settings.Field {
	if raw == nil {
		return settings.Field{}
	}
	f := settings.Field{Set: true}
	if string(raw) != "null" && json.Unmarshal(raw, &f.Value) != nil {
		fields[key] = "Must be a string or null."
	}
	return f
}

// urlField is nullable plus a URL check; an empty string clears like null.
func urlField(fields map[string]string, key string, raw json.RawMessage) settings.Field {
	f := nullable(fields, key, raw)
	if f.Value != nil && strings.TrimSpace(*f.Value) == "" {
		f.Value = nil
	}
	if f.Value != nil {
		if msg := provider.CheckBaseURL(*f.Value); msg != "" {
			fields[key] = msg
		}
	}
	return f
}

// testSearch runs a sample query against the saved search provider; failures are ok=false with a message.
func (a *server) testSearch(w http.ResponseWriter, r *http.Request) {
	c, err := a.settings.Search(r.Context())
	if errors.Is(err, settings.ErrSecretUnreadable) {
		writeJSON(w, http.StatusOK, testResult{Message: "The stored search API key cannot be decrypted (was secret.key replaced?). Please enter the API key again."})
		return
	}
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), search.TestTimeout)
	defer cancel()
	msg, err := search.Test(ctx, c.Kind, c.URL, c.APIKey)
	if err != nil {
		writeJSON(w, http.StatusOK, testResult{Message: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, testResult{OK: true, Message: msg})
}
