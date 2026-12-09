package db

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"
)

// migrate applies migrations/NNNN_name.sql files from fsys that are newer than
// the database's PRAGMA user_version, in order, each in its own transaction.
// Numbers must start at 1 and have no gaps or duplicates.
func migrate(ctx context.Context, db *sql.DB, fsys fs.FS) error {
	files, err := migrationFiles(fsys)
	if err != nil {
		return err
	}
	var current int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&current); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	if current > len(files) {
		// An older binary on a newer database would misread the data.
		return fmt.Errorf("database schema version %d is newer than this server (%d); use a newer alfred-server", current, len(files))
	}
	for i := current; i < len(files); i++ {
		if err := apply(ctx, db, fsys, files[i], i+1); err != nil {
			return err
		}
	}
	return nil
}

// migrationFiles returns the migration paths sorted by number, index i holding version i+1.
func migrationFiles(fsys fs.FS) ([]string, error) {
	entries, err := fs.ReadDir(fsys, "migrations")
	if err != nil {
		return nil, fmt.Errorf("read migrations: %w", err)
	}
	files := make([]string, len(entries))
	for _, e := range entries {
		num, _, ok := strings.Cut(e.Name(), "_")
		n, err := strconv.Atoi(num)
		if !ok || err != nil || !strings.HasSuffix(e.Name(), ".sql") {
			return nil, fmt.Errorf("migration %q: name must be NNNN_name.sql", e.Name())
		}
		if n < 1 || n > len(files) || files[n-1] != "" {
			return nil, fmt.Errorf("migration %q: numbers must run 1..%d without gaps or duplicates", e.Name(), len(files))
		}
		files[n-1] = path.Join("migrations", e.Name())
	}
	return files, nil
}

func apply(ctx context.Context, db *sql.DB, fsys fs.FS, file string, version int) error {
	script, err := fs.ReadFile(fsys, file)
	if err != nil {
		return fmt.Errorf("read %s: %w", file, err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit
	if _, err := tx.ExecContext(ctx, string(script)); err != nil {
		return fmt.Errorf("apply %s: %w", file, err)
	}
	// PRAGMA takes no parameters; version is an int we computed.
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", version)); err != nil {
		return fmt.Errorf("set schema version %d: %w", version, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit %s: %w", file, err)
	}
	return nil
}
