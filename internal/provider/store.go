// Package provider stores AI provider connections and tests them.
package provider

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/platteXDlol/alfred-server/internal/id"
	"github.com/platteXDlol/alfred-server/internal/secretbox"
)

// Kind is the API dialect of a provider (contract: ProviderKind).
type Kind string

const (
	OpenAI    Kind = "openai-compatible"
	Anthropic Kind = "anthropic-compatible"
)

// ErrNotFound means no provider has the given id.
var ErrNotFound = errors.New("provider not found")

// Provider is a stored connection; the API key itself never leaves the store.
type Provider struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Kind      Kind   `json:"kind"`
	BaseURL   string `json:"baseUrl"`
	HasAPIKey bool   `json:"hasApiKey"`
}

// Input creates a provider. A nil or empty APIKey means no key.
type Input struct {
	Name    string
	Kind    Kind
	BaseURL string
	APIKey  *string
}

// Patch changes a provider; nil fields stay. With SetAPIKey, APIKey replaces the
// key (nil or empty removes it).
type Patch struct {
	Name      *string
	BaseURL   *string
	SetAPIKey bool
	APIKey    *string
}

// Store keeps providers in the database, API keys encrypted with box.
type Store struct {
	db      *sql.DB
	box     *secretbox.Box
	client  *http.Client
	timeout time.Duration
}

// NewStore returns a Store.
func NewStore(db *sql.DB, box *secretbox.Box) *Store {
	return &Store{db: db, box: box, client: &http.Client{
		// No redirects: they could carry the API key to another host.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, timeout: testTimeout}
}

const columns = "id, name, kind, base_url, api_key_enc IS NOT NULL"

// List returns all providers ordered by creation.
func (s *Store) List(ctx context.Context) ([]Provider, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+columns+" FROM provider ORDER BY created_at, id")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	list := []Provider{}
	for rows.Next() {
		var p Provider
		if err := rows.Scan(&p.ID, &p.Name, &p.Kind, &p.BaseURL, &p.HasAPIKey); err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	return list, rows.Err()
}

// Get returns one provider or ErrNotFound.
func (s *Store) Get(ctx context.Context, id string) (Provider, error) {
	var p Provider
	err := s.db.QueryRowContext(ctx, "SELECT "+columns+" FROM provider WHERE id = ?", id).
		Scan(&p.ID, &p.Name, &p.Kind, &p.BaseURL, &p.HasAPIKey)
	if errors.Is(err, sql.ErrNoRows) {
		return Provider{}, ErrNotFound
	}
	return p, err
}

// Create stores a new provider. The input must be valid (see CheckBaseURL).
func (s *Store) Create(ctx context.Context, in Input) (Provider, error) {
	pid := id.New("prov")
	enc, err := s.seal(in.APIKey, pid)
	if err != nil {
		return Provider{}, err
	}
	if _, err := s.db.ExecContext(ctx,
		"INSERT INTO provider (id, name, kind, base_url, api_key_enc) VALUES (?, ?, ?, ?, ?)",
		pid, in.Name, in.Kind, normalizeBaseURL(in.BaseURL), enc); err != nil {
		return Provider{}, fmt.Errorf("create provider: %w", err)
	}
	return s.Get(ctx, pid)
}

// Update applies patch and returns the changed provider, or ErrNotFound.
func (s *Store) Update(ctx context.Context, id string, patch Patch) (Provider, error) {
	var baseURL *string
	if patch.BaseURL != nil {
		baseURL = new(normalizeBaseURL(*patch.BaseURL))
	}
	var enc any
	if patch.SetAPIKey {
		var err error
		if enc, err = s.seal(patch.APIKey, id); err != nil {
			return Provider{}, err
		}
	}
	res, err := s.db.ExecContext(ctx, `UPDATE provider SET
		name = COALESCE(?, name),
		base_url = COALESCE(?, base_url),
		api_key_enc = CASE WHEN ? THEN ? ELSE api_key_enc END,
		updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
		WHERE id = ?`, patch.Name, baseURL, patch.SetAPIKey, enc, id)
	if err != nil {
		return Provider{}, fmt.Errorf("update provider: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return Provider{}, err
	} else if n == 0 {
		return Provider{}, ErrNotFound
	}
	return s.Get(ctx, id)
}

// Delete removes a provider, or returns ErrNotFound.
func (s *Store) Delete(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM provider WHERE id = ?", id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrNotFound
	}
	return nil
}

// apiKey returns the decrypted key of a provider, "" if it has none.
func (s *Store) apiKey(ctx context.Context, id string) (string, error) {
	var enc sql.NullString
	err := s.db.QueryRowContext(ctx, "SELECT api_key_enc FROM provider WHERE id = ?", id).Scan(&enc)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil || !enc.Valid {
		return "", err
	}
	key, err := s.box.Open(enc.String, id)
	if err != nil {
		return "", fmt.Errorf("%w: %w", errUndecryptable, err)
	}
	return key, nil
}

// errUndecryptable means a stored key does not open with the current secret.key.
var errUndecryptable = errors.New("stored API key cannot be decrypted")

// seal encrypts key for row id; nil or empty becomes SQL NULL.
func (s *Store) seal(key *string, id string) (any, error) {
	if key == nil || *key == "" {
		return nil, nil
	}
	return s.box.Seal(*key, id)
}

// CheckBaseURL returns a message if raw is not a usable provider URL, else "".
// LAN and localhost are allowed on purpose: local models are a main use case.
func CheckBaseURL(raw string) string {
	u, err := url.Parse(raw)
	switch {
	case err != nil || len(raw) > 2048:
		return "Must be a valid URL."
	case u.Scheme != "http" && u.Scheme != "https":
		return "Must start with http:// or https://."
	case u.Host == "" || u.Hostname() == "":
		return "Must contain a host."
	case u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(raw, "?#"):
		return "Must not contain user:password@, ?query or #fragment."
	}
	return ""
}

func normalizeBaseURL(raw string) string { return strings.TrimRight(raw, "/") }
