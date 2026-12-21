// Package turns stores the recent voice turns with their route and timings (contract: Turn).
package turns

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/platteXDlol/alfred-server/internal/id"
	"github.com/platteXDlol/alfred-server/internal/turn"
)

// Decided retention: transcripts are personal data.
const (
	MaxTurns = 1000
	MaxAge   = 30 * 24 * time.Hour
)

const timeFormat = "2006-01-02T15:04:05.000000000Z" // fixed width: text order = time order

// Turn is the contract's Turn.
type Turn struct {
	ID         string    `json:"id"`
	DeviceID   string    `json:"deviceId"`
	StartedAt  time.Time `json:"startedAt"`
	Path       turn.Path `json:"path"`
	Transcript string    `json:"transcript"`
	TimingsMs  Timings   `json:"timingsMs"`
}

// Timings in milliseconds from end of speech; nil = stage not reached (omitted).
type Timings struct {
	SpeechToText *int64 `json:"speechToText,omitempty"`
	FirstToken   *int64 `json:"firstToken,omitempty"`
	FirstAudio   *int64 `json:"firstAudio,omitempty"`
	Total        *int64 `json:"total,omitempty"`
}

// Store keeps the turns in the database.
type Store struct{ db *sql.DB }

// NewStore returns a Store.
func NewStore(db *sql.DB) *Store { return &Store{db: db} }

// ms turns a recorded duration into a column value; 0 = not reached.
func ms(d time.Duration) any {
	if d == 0 {
		return nil
	}
	return d.Milliseconds()
}

// Add stores a turn that a route answered (Path "" is skipped) and prunes old turns.
func (s *Store) Add(ctx context.Context, deviceID string, r turn.Record) error {
	if r.Path == "" {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `INSERT INTO turn (id, device_id, started_at, path, transcript,
		speech_to_text, first_token, first_audio, total) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id.New("turn"), deviceID, r.StartedAt.UTC().Format(timeFormat), r.Path, r.Transcript,
		ms(r.SpeechToText), ms(r.FirstToken), ms(r.FirstAudio), ms(r.Total)); err != nil {
		return fmt.Errorf("store turn: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM turn WHERE started_at < ? OR id NOT IN
		(SELECT id FROM turn ORDER BY started_at DESC LIMIT ?)`,
		time.Now().Add(-MaxAge).UTC().Format(timeFormat), MaxTurns); err != nil {
		return fmt.Errorf("prune turns: %w", err)
	}
	return tx.Commit()
}

// List returns up to limit turns, newest first.
func (s *Store) List(ctx context.Context, limit int) ([]Turn, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, device_id, started_at, path, transcript,
		speech_to_text, first_token, first_audio, total FROM turn ORDER BY started_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Turn{}
	for rows.Next() {
		var t Turn
		var started string
		if err := rows.Scan(&t.ID, &t.DeviceID, &started, &t.Path, &t.Transcript,
			&t.TimingsMs.SpeechToText, &t.TimingsMs.FirstToken, &t.TimingsMs.FirstAudio, &t.TimingsMs.Total); err != nil {
			return nil, err
		}
		if t.StartedAt, err = time.Parse(timeFormat, started); err != nil {
			return nil, fmt.Errorf("turn %s: %w", t.ID, err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
