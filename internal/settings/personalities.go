package settings

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/platteXDlol/alfred-server/internal/id"
)

// Personality is a saved own character description (contract: Personality).
type Personality struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"createdAt"`
}

var (
	// ErrPersonalityNotFound means there is no saved personality with that id.
	ErrPersonalityNotFound = errors.New("personality not found")
	// ErrNameTaken means another saved personality has this name (ignoring case).
	ErrNameTaken = errors.New("personality name taken")
)

// Personalities returns the saved personalities, oldest first.
func (s *Store) Personalities(ctx context.Context) ([]Personality, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, name, text, created_at FROM personality ORDER BY created_at, rowid")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	list := []Personality{}
	for rows.Next() {
		p, err := scanPersonality(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	return list, rows.Err()
}

func scanPersonality(row interface{ Scan(...any) error }) (Personality, error) {
	var p Personality
	var created string
	if err := row.Scan(&p.ID, &p.Name, &p.Text, &created); err != nil {
		return Personality{}, err
	}
	var err error
	p.CreatedAt, err = time.Parse(time.RFC3339, created)
	return p, err
}

// nameTaken reports whether another personality than id has the name; the unique index is the backstop.
func nameTaken(ctx context.Context, tx *sql.Tx, name, id string) error {
	var taken bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM personality WHERE name = ? COLLATE NOCASE AND id <> ?)", name, id).Scan(&taken); err != nil {
		return err
	}
	if taken {
		return ErrNameTaken
	}
	return nil
}

// CreatePersonality saves a personality; it does not choose it.
func (s *Store) CreatePersonality(ctx context.Context, name, text string) (Personality, error) {
	p := Personality{ID: id.New("pers"), Name: name, Text: text, CreatedAt: time.Now().UTC().Truncate(time.Second)}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Personality{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := nameTaken(ctx, tx, name, p.ID); err != nil {
		return Personality{}, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO personality (id, name, text, created_at) VALUES (?, ?, ?, ?)",
		p.ID, p.Name, p.Text, p.CreatedAt.Format(time.RFC3339)); err != nil {
		return Personality{}, err
	}
	return p, tx.Commit()
}

// UpdatePersonality changes the name and/or the text; nil leaves a field as it is.
func (s *Store) UpdatePersonality(ctx context.Context, id string, name, text *string) (Personality, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Personality{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if name != nil {
		if err := nameTaken(ctx, tx, *name, id); err != nil {
			return Personality{}, err
		}
	}
	p, err := scanPersonality(tx.QueryRowContext(ctx, `UPDATE personality SET name = coalesce(?, name), text = coalesce(?, text)
		WHERE id = ? RETURNING id, name, text, created_at`, name, text, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Personality{}, ErrPersonalityNotFound
	}
	if err != nil {
		return Personality{}, err
	}
	return p, tx.Commit()
}

// DeletePersonality removes it; if it is the active one, Alfred is the butler again.
func (s *Store) DeletePersonality(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, "UPDATE settings SET personality_preset = 'butler' WHERE personality_preset = 'custom' AND personality_id = ?", id); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, "DELETE FROM personality WHERE id = ?", id) // personality_id: ON DELETE SET NULL
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrPersonalityNotFound
	}
	return tx.Commit()
}
