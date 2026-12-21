// Package conversations stores what was said with each device: conversations of
// exchanges (question, answer, sources), so the full model can follow up (T15b).
package conversations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/platteXDlol/alfred-server/internal/id"
	"github.com/platteXDlol/alfred-server/internal/turn"
)

// MaxAge is the decided retention: conversations are personal data.
const MaxAge = 90 * 24 * time.Hour

const timeFormat = "2006-01-02T15:04:05.000000000Z" // fixed width: text order = time order

// Source is a web page an answer was based on.
type Source struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

// Exchange is one question and Alfred's answer.
type Exchange struct {
	At      time.Time `json:"at"`
	Path    turn.Path `json:"path"`
	User    string    `json:"user"`
	Answer  string    `json:"answer"`
	Sources []Source  `json:"sources,omitempty"`
}

// Conversation is one session with a device (export).
type Conversation struct {
	ID        string     `json:"id"`
	DeviceID  string     `json:"deviceId"`
	StartedAt time.Time  `json:"startedAt"`
	Exchanges []Exchange `json:"exchanges"`
}

// Store keeps the conversations in the database.
type Store struct{ db *sql.DB }

// NewStore returns a Store.
func NewStore(db *sql.DB) *Store { return &Store{db: db} }

func ts(t time.Time) string { return t.UTC().Format(timeFormat) }

// Add appends e to the device's conversation, or starts a new one when the last exchange
// is more than idle before e.At; then it prunes conversations older than MaxAge.
func (s *Store) Add(ctx context.Context, deviceID string, idle time.Duration, e Exchange) error {
	var sources any
	if len(e.Sources) > 0 {
		b, err := json.Marshal(e.Sources)
		if err != nil {
			return err
		}
		sources = string(b)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var conv string
	err = tx.QueryRowContext(ctx, `SELECT id FROM conversation WHERE device_id = ? AND last_at >= ?
		ORDER BY last_at DESC LIMIT 1`, deviceID, ts(e.At.Add(-idle))).Scan(&conv)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		conv = id.New("conv")
		if _, err := tx.ExecContext(ctx, "INSERT INTO conversation (id, device_id, started_at, last_at) VALUES (?, ?, ?, ?)",
			conv, deviceID, ts(e.At), ts(e.At)); err != nil {
			return fmt.Errorf("start conversation: %w", err)
		}
	case err != nil:
		return err
	default:
		if _, err := tx.ExecContext(ctx, "UPDATE conversation SET last_at = ? WHERE id = ?", ts(e.At), conv); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO exchange (conversation_id, at, path, user_text, answer, sources)
		VALUES (?, ?, ?, ?, ?, ?)`, conv, ts(e.At), e.Path, e.User, e.Answer, sources); err != nil {
		return fmt.Errorf("store exchange: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM conversation WHERE last_at < ?", ts(time.Now().Add(-MaxAge))); err != nil {
		return fmt.Errorf("prune conversations: %w", err)
	}
	return tx.Commit()
}

// Current returns the exchanges of the device's conversation that is still open at now
// (last exchange at most idle ago), oldest first; none when it ended.
func (s *Store) Current(ctx context.Context, deviceID string, now time.Time, idle time.Duration) ([]Exchange, error) {
	return s.exchanges(ctx, selectExchanges+`conversation_id = (SELECT id FROM conversation WHERE device_id = ? AND last_at >= ?
		ORDER BY last_at DESC LIMIT 1) ORDER BY at`, deviceID, ts(now.Add(-idle)))
}

// All returns every stored conversation with its exchanges, oldest first (export).
func (s *Store) All(ctx context.Context) ([]Conversation, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, device_id, started_at FROM conversation ORDER BY started_at")
	if err != nil {
		return nil, err
	}
	var all []Conversation
	for rows.Next() {
		var c Conversation
		var started string
		if err := rows.Scan(&c.ID, &c.DeviceID, &started); err != nil {
			_ = rows.Close()
			return nil, err
		}
		c.StartedAt, _ = time.Parse(timeFormat, started)
		all = append(all, c)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].Exchanges, err = s.exchanges(ctx, selectExchanges+"conversation_id = ? ORDER BY at", all[i].ID); err != nil {
			return nil, err
		}
	}
	return all, nil
}

const selectExchanges = "SELECT at, path, user_text, answer, sources FROM exchange WHERE "

// exchanges runs query, a constant selectExchanges + condition.
func (s *Store) exchanges(ctx context.Context, query string, args ...any) ([]Exchange, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var es []Exchange
	for rows.Next() {
		var e Exchange
		var at string
		var sources sql.NullString
		if err := rows.Scan(&at, &e.Path, &e.User, &e.Answer, &sources); err != nil {
			return nil, err
		}
		e.At, _ = time.Parse(timeFormat, at)
		if sources.Valid {
			if err := json.Unmarshal([]byte(sources.String), &e.Sources); err != nil {
				return nil, err
			}
		}
		es = append(es, e)
	}
	return es, rows.Err()
}

// DeleteAll deletes every conversation and also the voice turns (table turn), because
// they contain what was said (decided for DELETE /sessions); memory files stay.
func (s *Store) DeleteAll(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, q := range []string{"DELETE FROM exchange", "DELETE FROM conversation", "DELETE FROM turn"} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("delete conversations: %w", err)
		}
	}
	return tx.Commit()
}
