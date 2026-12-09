// Package db opens Alfred's SQLite database and keeps its schema up to date.
package db

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite" // pure-Go SQLite driver "sqlite"; no CGO, so the static build keeps working

	"github.com/platteXDlol/alfred-server/internal/id"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Per-connection settings: enforce foreign keys, let readers and the writer
// work in parallel (WAL), and wait up to 5 s for a lock instead of failing.
const pragmas = "_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"

// Open opens dataDir/alfred.db (creating dataDir with mode 0700 if needed),
// applies pending migrations and makes sure the one person exists.
func Open(ctx context.Context, dataDir string) (*sql.DB, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	path, err := filepath.Abs(filepath.Join(dataDir, "alfred.db"))
	if err != nil {
		return nil, err
	}
	dsn := (&url.URL{Scheme: "file", Path: path, RawQuery: pragmas}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	if err := setup(ctx, db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return db, nil
}

func setup(ctx context.Context, db *sql.DB) error {
	if err := migrate(ctx, db, migrations); err != nil {
		return err
	}
	// v1 has exactly one person; one statement, so it is atomic.
	_, err := db.ExecContext(ctx,
		"INSERT INTO person (id) SELECT ? WHERE NOT EXISTS (SELECT 1 FROM person)", id.New("person"))
	if err != nil {
		return fmt.Errorf("create person: %w", err)
	}
	return nil
}
