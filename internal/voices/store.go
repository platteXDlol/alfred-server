// Package voices stores uploaded custom voices: name and reference text in the database,
// the recording as 24 kHz mono PCM in <data dir>/voices (contract: /voices).
package voices

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/platteXDlol/alfred-server/internal/audio"
	"github.com/platteXDlol/alfred-server/internal/id"
)

// ErrNotFound means there is no voice with that id.
var ErrNotFound = errors.New("voice not found")

// Voice is a stored custom voice (contract: Voice).
type Voice struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	ReferenceText string    `json:"referenceText"`
	DurationMs    int       `json:"durationMs"`
	CreatedAt     time.Time `json:"createdAt"`
}

// Store keeps the voices.
type Store struct {
	db  *sql.DB
	dir string
}

// NewStore returns a store with the recordings in dataDir/voices.
func NewStore(d *sql.DB, dataDir string) *Store {
	return &Store{db: d, dir: filepath.Join(dataDir, "voices")}
}

func (s *Store) file(id string) string { return filepath.Join(s.dir, id+".pcm") }

// Create stores a recording (audio.VoiceFormat PCM) with its name and reference text.
func (s *Store) Create(ctx context.Context, name, referenceText string, pcm []byte) (Voice, error) {
	v := Voice{
		ID: id.New("voice"), Name: name, ReferenceText: referenceText,
		DurationMs: len(pcm) * 1000 / audio.VoiceFormat.BytesPerSecond(),
		CreatedAt:  time.Now().UTC().Truncate(time.Second),
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return Voice{}, err
	}
	// The file first: a row without its recording would break every turn that uses it.
	if err := os.WriteFile(s.file(v.ID), pcm, 0o600); err != nil {
		return Voice{}, err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO voice (id, name, reference_text, duration_ms, created_at) VALUES (?, ?, ?, ?, ?)`,
		v.ID, v.Name, v.ReferenceText, v.DurationMs, v.CreatedAt.Format(time.RFC3339))
	if err != nil {
		_ = os.Remove(s.file(v.ID))
		return Voice{}, err
	}
	return v, nil
}

const columns = `SELECT id, name, reference_text, duration_ms, created_at FROM voice`

func scan(row interface{ Scan(...any) error }) (Voice, error) {
	var v Voice
	var created string
	if err := row.Scan(&v.ID, &v.Name, &v.ReferenceText, &v.DurationMs, &created); err != nil {
		return Voice{}, err
	}
	var err error
	v.CreatedAt, err = time.Parse(time.RFC3339, created)
	return v, err
}

// List returns all voices, oldest first.
func (s *Store) List(ctx context.Context) ([]Voice, error) {
	rows, err := s.db.QueryContext(ctx, columns+` ORDER BY created_at, rowid`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	list := []Voice{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, v)
	}
	return list, rows.Err()
}

// Get returns one voice or ErrNotFound.
func (s *Store) Get(ctx context.Context, id string) (Voice, error) {
	v, err := scan(s.db.QueryRowContext(ctx, columns+` WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Voice{}, ErrNotFound
	}
	return v, err
}

// Update changes the name and/or the reference text; nil leaves a field as it is.
func (s *Store) Update(ctx context.Context, id string, name, referenceText *string) (Voice, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE voice SET name = coalesce(?, name), reference_text = coalesce(?, reference_text) WHERE id = ?`,
		name, referenceText, id)
	if err != nil {
		return Voice{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Voice{}, ErrNotFound
	}
	return s.Get(ctx, id)
}

// Delete removes the voice and its recording; a text-to-speech choice using it falls back
// to the provider's default voice (ON DELETE SET NULL).
func (s *Store) Delete(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM voice WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if err := os.Remove(s.file(id)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Audio returns the stored recording as audio.VoiceFormat PCM.
func (s *Store) Audio(ctx context.Context, id string) ([]byte, error) {
	if _, err := s.Get(ctx, id); err != nil {
		return nil, err
	}
	return os.ReadFile(s.file(id))
}
