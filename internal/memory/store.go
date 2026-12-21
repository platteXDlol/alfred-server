// Package memory stores Alfred's long-term memory: USER.md (who the person is) and
// MEMORY.md (facts, notes), one line per entry, with a size limit from the settings.
package memory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// File is a memory file (contract: /memory/{file}).
type File string

const (
	User  File = "user"   // USER.md
	Notes File = "memory" // MEMORY.md
)

// Name is the file name shown to the owner and the model.
func (f File) Name() string {
	if f == User {
		return "USER.md"
	}
	return "MEMORY.md"
}

// Doc is a memory file with its size (contract: MemoryFile).
type Doc struct {
	File    File   `json:"file"`
	Content string `json:"content"`
	Size    int    `json:"sizeBytes"`
	Limit   int    `json:"limitBytes"`
}

var (
	ErrUnknownFile  = errors.New("unknown memory file")
	ErrInvalidEntry = errors.New("an entry must be one non-empty line")
	ErrNoMatch      = errors.New("no line contains that text")
	ErrAmbiguous    = errors.New("more than one line contains that text; use a longer piece")
)

// TooLargeError: the change would grow the file past its limit; nothing was saved.
type TooLargeError struct {
	File        File
	Size, Limit int
}

func (e *TooLargeError) Error() string {
	return fmt.Sprintf("%s would be %d bytes; the limit is %d. Nothing was saved.", e.File.Name(), e.Size, e.Limit)
}

// limits per memory_size: small fits small local models (the Hermes budgets).
var factors = map[string]int{"small": 1, "medium": 2, "large": 4}

func limit(size string, f File) int {
	if f == User {
		return 1375 * factors[size]
	}
	return 2200 * factors[size]
}

// Store keeps the memory files in the database.
type Store struct{ db *sql.DB }

// NewStore returns a Store.
func NewStore(db *sql.DB) *Store { return &Store{db: db} }

type querier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func read(ctx context.Context, q querier, f File) (Doc, error) {
	if f != User && f != Notes {
		return Doc{}, ErrUnknownFile
	}
	var size string
	d := Doc{File: f}
	err := q.QueryRowContext(ctx, `SELECT s.memory_size, COALESCE(m.content, '')
		FROM settings s LEFT JOIN memory m ON m.file = ?`, f).Scan(&size, &d.Content)
	if err != nil {
		return Doc{}, fmt.Errorf("read %s: %w", f.Name(), err)
	}
	d.Size, d.Limit = len(d.Content), limit(size, f)
	return d, nil
}

// Get returns a memory file; a file never written is empty.
func (s *Store) Get(ctx context.Context, f File) (Doc, error) { return read(ctx, s.db, f) }

// Put replaces the whole file (dashboard).
func (s *Store) Put(ctx context.Context, f File, content string) (Doc, error) {
	return s.edit(ctx, f, func(string) (string, error) { return content, nil })
}

// Add appends the entry as a "- " line.
func (s *Store) Add(ctx context.Context, f File, entry string) error {
	line, err := clean(entry)
	if err != nil {
		return err
	}
	_, err = s.edit(ctx, f, func(c string) (string, error) {
		if c != "" && !strings.HasSuffix(c, "\n") {
			c += "\n"
		}
		return c + line + "\n", nil
	})
	return err
}

// Replace swaps the one line that contains old for the entry.
func (s *Store) Replace(ctx context.Context, f File, old, entry string) error {
	line, err := clean(entry)
	if err != nil {
		return err
	}
	return s.editLine(ctx, f, old, func(lines []string, i int) []string { lines[i] = line; return lines })
}

// Remove deletes the one line that contains old.
func (s *Store) Remove(ctx context.Context, f File, old string) error {
	return s.editLine(ctx, f, old, func(lines []string, i int) []string { return append(lines[:i], lines[i+1:]...) })
}

func (s *Store) editLine(ctx context.Context, f File, old string, change func([]string, int) []string) error {
	_, err := s.edit(ctx, f, func(c string) (string, error) {
		needle := strings.TrimSpace(old)
		lines := strings.Split(c, "\n")
		hit := -1
		for i, l := range lines {
			if needle == "" || !strings.Contains(l, needle) {
				continue
			}
			if hit >= 0 {
				return "", ErrAmbiguous
			}
			hit = i
		}
		if hit < 0 {
			return "", ErrNoMatch
		}
		return strings.Join(change(lines, hit), "\n"), nil
	})
	return err
}

// edit changes a file in one transaction. It refuses only growth past the limit, so a
// file over a lowered limit is kept and can still shrink.
func (s *Store) edit(ctx context.Context, f File, change func(string) (string, error)) (Doc, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Doc{}, err
	}
	defer func() { _ = tx.Rollback() }()
	d, err := read(ctx, tx, f)
	if err != nil {
		return Doc{}, err
	}
	content, err := change(d.Content)
	if err != nil {
		return Doc{}, err
	}
	if len(content) > d.Limit && len(content) > d.Size {
		return Doc{}, &TooLargeError{File: f, Size: len(content), Limit: d.Limit}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO memory (file, content) VALUES (?, ?)
		ON CONFLICT (file) DO UPDATE SET content = excluded.content`, f, content); err != nil {
		return Doc{}, fmt.Errorf("save %s: %w", f.Name(), err)
	}
	d.Content, d.Size = content, len(content)
	return d, tx.Commit()
}

// clean makes an entry one "- " line.
func clean(entry string) (string, error) {
	e := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(entry), "- "))
	if e == "" || e == "-" || strings.ContainsAny(e, "\r\n") {
		return "", ErrInvalidEntry
	}
	return "- " + e, nil
}
