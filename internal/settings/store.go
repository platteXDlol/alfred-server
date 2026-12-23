// Package settings stores the assistant settings: name, form of address, model
// choices, Home Assistant and web search (contract: Settings).
package settings

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/platteXDlol/alfred-server/internal/secretbox"
	"github.com/platteXDlol/alfred-server/internal/weather"
)

// Role is a job Alfred needs a model for (contract: ModelSettings keys).
type Role string

const (
	SpeechToText Role = "speechToText"
	TextToSpeech Role = "textToSpeech"
	FastModel    Role = "fastModel"
	FullModel    Role = "fullModel"
)

// Roles lists every role in display order.
var Roles = []Role{SpeechToText, TextToSpeech, FastModel, FullModel}

// ModelRef is the provider and model chosen for a role; Voice is only for text to speech.
type ModelRef struct {
	ProviderID string `json:"providerId"`
	Model      string `json:"model"`
	Voice      string `json:"voice,omitempty"`
	// ContextTokens is the LLM's context size; 0 = detect it from the provider.
	ContextTokens int `json:"contextTokens,omitempty"`
	// CustomVoiceID is an uploaded voice (package voices) for text to speech; "" = none.
	CustomVoiceID string `json:"customVoiceId,omitempty"`
}

// Models holds the choice per role; nil means not set.
type Models struct {
	SpeechToText *ModelRef `json:"speechToText"`
	TextToSpeech *ModelRef `json:"textToSpeech"`
	FastModel    *ModelRef `json:"fastModel"`
	FullModel    *ModelRef `json:"fullModel"`
	// FastModelAnswers: the fast model's plain-text reply is spoken (true) or handed to the full model.
	FastModelAnswers bool `json:"fastModelAnswers"`
	// FullModelThinking: a reasoning full model may think before it answers (slower).
	FullModelThinking bool `json:"fullModelThinking"`
}

func (m *Models) slot(r Role) **ModelRef {
	switch r {
	case SpeechToText:
		return &m.SpeechToText
	case TextToSpeech:
		return &m.TextToSpeech
	case FastModel:
		return &m.FastModel
	default:
		return &m.FullModel
	}
}

// Settings is what the API returns; secrets only appear as Has… flags.
type Settings struct {
	AssistantName      string             `json:"assistantName"`
	FormOfAddress      string             `json:"formOfAddress"`
	Language           *string            `json:"language"`           // ISO 639-1; nil = the user's language
	MemorySize         string             `json:"memorySize"`         // small, medium or large (limits: package memory)
	SessionIdleMinutes int                `json:"sessionIdleMinutes"` // a device's conversation ends after this much silence
	Personality        PersonalitySetting `json:"personality"`
	WeatherLocation    *weather.Location  `json:"weatherLocation"` // nil = not set
	Models             Models             `json:"models"`
	HomeAssistant      struct {
		URL      *string `json:"url"`
		HasToken bool    `json:"hasToken"`
	} `json:"homeAssistant"`
	Search struct {
		Kind      *string `json:"kind"`
		URL       *string `json:"url"`
		HasAPIKey bool    `json:"hasApiKey"`
	} `json:"search"`
}

// PersonalitySetting is the chosen character of the system prompt (contract: PersonalitySetting).
type PersonalitySetting struct {
	Preset   string  `json:"preset"`   // butler, friendly, brief or custom
	CustomID *string `json:"customId"` // saved personality used by custom; kept with the other presets
	Text     string  `json:"-"`        // text of CustomID, for the system prompt
}

// ErrPersonalityMissing means custom would have no (existing) saved personality; nothing was changed.
var ErrPersonalityMissing = errors.New("the custom personality needs a saved personality")

// Field is a nullable value in a patch: Set=false keeps it, Value=nil clears it.
type Field struct {
	Set   bool
	Value *string
}

// Patch changes settings; nil pointers and unset fields stay. A role present in
// Models is replaced (nil clears it). An empty secret removes it.
type Patch struct {
	AssistantName      *string
	FormOfAddress      *string
	Language           Field
	MemorySize         *string
	SessionIdleMinutes *int
	PersonalityPreset  *string
	PersonalityID      Field
	WeatherSet         bool // WeatherLocation is sent; nil clears it
	WeatherLocation    *weather.Location
	Models             map[Role]*ModelRef
	FastModelAnswers   *bool
	FullModelThinking  *bool
	HAURL              Field
	HAToken            Field
	SearchKind         Field
	SearchURL          Field
	SearchAPIKey       Field
}

// UnknownProviderError lists the roles whose provider does not exist.
type UnknownProviderError struct{ Roles []Role }

func (e *UnknownProviderError) Error() string {
	return fmt.Sprintf("no such provider for %v", e.Roles)
}

// Secrets are bound to their field (secretbox associated data), so ciphertexts cannot be swapped.
const (
	haTokenOwner   = "settings.homeAssistant.token"
	searchKeyOwner = "settings.search.apiKey"
)

// Store keeps the settings in the database, secrets sealed with box.
type Store struct {
	db  *sql.DB
	box *secretbox.Box
}

// NewStore returns a Store.
func NewStore(db *sql.DB, box *secretbox.Box) *Store { return &Store{db: db, box: box} }

// Get returns the current settings.
func (s *Store) Get(ctx context.Context) (Settings, error) { return get(ctx, s.db) }

type querier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func get(ctx context.Context, q querier) (Settings, error) {
	var st Settings
	var wName, wCountry sql.NullString
	var wLat, wLon sql.NullFloat64
	err := q.QueryRowContext(ctx, `SELECT assistant_name, form_of_address, language, memory_size, session_idle_minutes,
		personality_preset, personality_id, coalesce((SELECT text FROM personality WHERE id = personality_id), ''), ha_url, ha_token_enc IS NOT NULL, search_kind, search_url, search_api_key_enc IS NOT NULL, fast_model_answers, full_model_thinking,
		weather_name, weather_country, weather_latitude, weather_longitude
		FROM settings`).Scan(&st.AssistantName, &st.FormOfAddress, &st.Language, &st.MemorySize, &st.SessionIdleMinutes,
		&st.Personality.Preset, &st.Personality.CustomID, &st.Personality.Text, &st.HomeAssistant.URL, &st.HomeAssistant.HasToken, &st.Search.Kind, &st.Search.URL, &st.Search.HasAPIKey, &st.Models.FastModelAnswers, &st.Models.FullModelThinking,
		&wName, &wCountry, &wLat, &wLon)
	if err != nil {
		return Settings{}, fmt.Errorf("read settings: %w", err)
	}
	if wName.Valid {
		st.WeatherLocation = &weather.Location{Name: wName.String, Country: wCountry.String, Latitude: wLat.Float64, Longitude: wLon.Float64}
	}
	rows, err := q.QueryContext(ctx, "SELECT role, provider_id, model, voice, context_tokens, custom_voice_id FROM model_choice")
	if err != nil {
		return Settings{}, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var role Role
		var ref ModelRef
		var voice, customVoice sql.NullString
		var ctxTokens sql.NullInt64
		if err := rows.Scan(&role, &ref.ProviderID, &ref.Model, &voice, &ctxTokens, &customVoice); err != nil {
			return Settings{}, err
		}
		ref.Voice, ref.ContextTokens, ref.CustomVoiceID = voice.String, int(ctxTokens.Int64), customVoice.String
		*st.Models.slot(role) = &ref
	}
	return st, rows.Err()
}

// Update applies p in one transaction and returns the new settings. If a model
// points to a missing provider, nothing changes and *UnknownProviderError is returned.
func (s *Store) Update(ctx context.Context, p Patch) (Settings, error) {
	haToken, err := s.seal(p.HAToken, haTokenOwner)
	if err != nil {
		return Settings{}, err
	}
	searchKey, err := s.seal(p.SearchAPIKey, searchKeyOwner)
	if err != nil {
		return Settings{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Settings{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if err := setModels(ctx, tx, p.Models); err != nil {
		return Settings{}, err
	}
	if id := p.PersonalityID.Value; id != nil {
		var exists bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM personality WHERE id = ?)", *id).Scan(&exists); err != nil {
			return Settings{}, err
		}
		if !exists {
			return Settings{}, ErrPersonalityMissing
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE settings SET
		assistant_name = COALESCE(?, assistant_name),
		form_of_address = COALESCE(?, form_of_address),
		language = CASE WHEN ? THEN ? ELSE language END,
		memory_size = COALESCE(?, memory_size),
		session_idle_minutes = COALESCE(?, session_idle_minutes),
		personality_preset = COALESCE(?, personality_preset),
		personality_id = CASE WHEN ? THEN ? ELSE personality_id END,
		fast_model_answers = COALESCE(?, fast_model_answers),
		full_model_thinking = COALESCE(?, full_model_thinking),
		ha_url = CASE WHEN ? THEN ? ELSE ha_url END,
		ha_token_enc = CASE WHEN ? THEN ? ELSE ha_token_enc END,
		search_kind = CASE WHEN ? THEN ? ELSE search_kind END,
		search_url = CASE WHEN ? THEN ? ELSE search_url END,
		search_api_key_enc = CASE WHEN ? THEN ? ELSE search_api_key_enc END,
		updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')`,
		p.AssistantName, p.FormOfAddress, p.Language.Set, p.Language.Value, p.MemorySize, p.SessionIdleMinutes, p.PersonalityPreset, p.PersonalityID.Set, p.PersonalityID.Value, p.FastModelAnswers, p.FullModelThinking,
		p.HAURL.Set, p.HAURL.Value,
		p.HAToken.Set, haToken,
		p.SearchKind.Set, p.SearchKind.Value,
		p.SearchURL.Set, p.SearchURL.Value,
		p.SearchAPIKey.Set, searchKey); err != nil {
		return Settings{}, fmt.Errorf("update settings: %w", err)
	}
	if p.WeatherSet {
		l := p.WeatherLocation
		if l == nil {
			l = &weather.Location{}
		}
		set := p.WeatherLocation != nil
		if _, err := tx.ExecContext(ctx, `UPDATE settings SET weather_name = ?, weather_country = ?, weather_latitude = ?, weather_longitude = ?`,
			sql.NullString{String: l.Name, Valid: set}, sql.NullString{String: l.Country, Valid: set},
			sql.NullFloat64{Float64: l.Latitude, Valid: set}, sql.NullFloat64{Float64: l.Longitude, Valid: set}); err != nil {
			return Settings{}, fmt.Errorf("update weather location: %w", err)
		}
	}
	st, err := get(ctx, tx)
	if err != nil {
		return Settings{}, err
	}
	// Checked after the update: the choice may come from the patch or be the stored one.
	if st.Personality.Preset == "custom" && st.Personality.CustomID == nil {
		return Settings{}, ErrPersonalityMissing
	}
	return st, tx.Commit()
}

func setModels(ctx context.Context, tx *sql.Tx, models map[Role]*ModelRef) error {
	unknown := &UnknownProviderError{}
	for _, role := range Roles {
		ref, ok := models[role]
		switch {
		case !ok:
			continue
		case ref == nil:
			if _, err := tx.ExecContext(ctx, "DELETE FROM model_choice WHERE role = ?", role); err != nil {
				return err
			}
			continue
		}
		var exists bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM provider WHERE id = ?)", ref.ProviderID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			unknown.Roles = append(unknown.Roles, role)
			continue
		}
		voice := sql.NullString{String: ref.Voice, Valid: ref.Voice != ""}
		ctxTokens := sql.NullInt64{Int64: int64(ref.ContextTokens), Valid: ref.ContextTokens != 0}
		customVoice := sql.NullString{String: ref.CustomVoiceID, Valid: ref.CustomVoiceID != ""}
		if _, err := tx.ExecContext(ctx, `INSERT INTO model_choice (role, provider_id, model, voice, context_tokens, custom_voice_id) VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (role) DO UPDATE SET provider_id = excluded.provider_id, model = excluded.model, voice = excluded.voice,
			context_tokens = excluded.context_tokens, custom_voice_id = excluded.custom_voice_id`,
			role, ref.ProviderID, ref.Model, voice, ctxTokens, customVoice); err != nil {
			return fmt.Errorf("set %s: %w", role, err)
		}
	}
	if len(unknown.Roles) > 0 {
		return unknown
	}
	return nil
}

// UsedBy returns the roles that use the provider, in display order.
func (s *Store) UsedBy(ctx context.Context, providerID string) ([]Role, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT role FROM model_choice WHERE provider_id = ?", providerID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var used []Role
	for rows.Next() {
		var r Role
		if err := rows.Scan(&r); err != nil {
			return nil, err
		}
		used = append(used, r)
	}
	slices.SortFunc(used, func(a, b Role) int { return slices.Index(Roles, a) - slices.Index(Roles, b) })
	return used, rows.Err()
}

// ErrSecretUnreadable means a stored secret does not open with the current secret.key.
var ErrSecretUnreadable = errors.New("stored secret cannot be decrypted")

// HAConnection is how to reach Home Assistant; empty fields are not set.
type HAConnection struct {
	URL   string
	Token string
}

// HomeAssistant returns the saved URL and the decrypted token.
func (s *Store) HomeAssistant(ctx context.Context) (HAConnection, error) {
	var url, enc sql.NullString
	if err := s.db.QueryRowContext(ctx, "SELECT ha_url, ha_token_enc FROM settings").Scan(&url, &enc); err != nil {
		return HAConnection{}, fmt.Errorf("read home assistant settings: %w", err)
	}
	c := HAConnection{URL: url.String}
	if enc.Valid {
		var err error
		if c.Token, err = s.box.Open(enc.String, haTokenOwner); err != nil {
			return HAConnection{}, fmt.Errorf("%w: %w", ErrSecretUnreadable, err)
		}
	}
	return c, nil
}

// seal encrypts a secret field for owner; an unset field stays nil (unused),
// a null or empty value becomes SQL NULL (removed).
// SearchConnection is the chosen web search provider; empty fields are not set.
type SearchConnection struct {
	Kind   string
	URL    string
	APIKey string
}

// Search returns the search provider with its API key; only for the server's own calls.
func (s *Store) Search(ctx context.Context) (SearchConnection, error) {
	var kind, url, enc sql.NullString
	if err := s.db.QueryRowContext(ctx, "SELECT search_kind, search_url, search_api_key_enc FROM settings").Scan(&kind, &url, &enc); err != nil {
		return SearchConnection{}, fmt.Errorf("read search settings: %w", err)
	}
	c := SearchConnection{Kind: kind.String, URL: url.String}
	if enc.Valid {
		var err error
		if c.APIKey, err = s.box.Open(enc.String, searchKeyOwner); err != nil {
			return SearchConnection{}, fmt.Errorf("%w: %w", ErrSecretUnreadable, err)
		}
	}
	return c, nil
}

func (s *Store) seal(f Field, owner string) (any, error) {
	if !f.Set || f.Value == nil || strings.TrimSpace(*f.Value) == "" {
		return nil, nil
	}
	return s.box.Seal(*f.Value, owner)
}
