package db

import (
	"context"
	"database/sql"
	"testing"
	"testing/fstest"

	_ "modernc.org/sqlite"
)

func memDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1) // every :memory: connection is its own database
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func userVersion(t *testing.T, db *sql.DB) int {
	t.Helper()
	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func tableExists(t *testing.T, db *sql.DB, name string) bool {
	t.Helper()
	var n int
	if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?", name).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n == 1
}

var twoMigrations = fstest.MapFS{
	"migrations/0001_a.sql": {Data: []byte("CREATE TABLE a (x INTEGER);")},
	"migrations/0002_b.sql": {Data: []byte("CREATE TABLE b (x INTEGER);")},
}

func TestMigrateAppliesAllInOrder(t *testing.T) {
	db := memDB(t)
	if err := migrate(context.Background(), db, twoMigrations); err != nil {
		t.Fatal(err)
	}
	if v := userVersion(t, db); v != 2 {
		t.Fatalf("user_version = %d, want 2", v)
	}
	if !tableExists(t, db, "a") || !tableExists(t, db, "b") {
		t.Fatal("tables a and b must exist")
	}
}

func TestMigrateTwiceIsNoOp(t *testing.T) {
	db := memDB(t)
	ctx := context.Background()
	if err := migrate(ctx, db, twoMigrations); err != nil {
		t.Fatal(err)
	}
	// Would fail with "table a already exists" if 0001 ran again.
	if err := migrate(ctx, db, twoMigrations); err != nil {
		t.Fatalf("second run: %v", err)
	}
	if v := userVersion(t, db); v != 2 {
		t.Fatalf("user_version = %d, want 2", v)
	}
}

func TestMigrateOnlyRunsNewFiles(t *testing.T) {
	db := memDB(t)
	ctx := context.Background()
	first := fstest.MapFS{"migrations/0001_a.sql": twoMigrations["migrations/0001_a.sql"]}
	if err := migrate(ctx, db, first); err != nil {
		t.Fatal(err)
	}
	if err := migrate(ctx, db, twoMigrations); err != nil {
		t.Fatal(err)
	}
	if v := userVersion(t, db); v != 2 || !tableExists(t, db, "b") {
		t.Fatalf("user_version = %d, table b exists = %v; want 2, true", v, tableExists(t, db, "b"))
	}
}

func TestMigrateRollsBackFailedMigration(t *testing.T) {
	db := memDB(t)
	broken := fstest.MapFS{
		"migrations/0001_a.sql": twoMigrations["migrations/0001_a.sql"],
		"migrations/0002_b.sql": {Data: []byte("CREATE TABLE b (x INTEGER); THIS IS NOT SQL;")},
	}
	if err := migrate(context.Background(), db, broken); err == nil {
		t.Fatal("want error for broken migration")
	}
	if v := userVersion(t, db); v != 1 {
		t.Fatalf("user_version = %d, want 1 (0001 applied, 0002 rolled back)", v)
	}
	if tableExists(t, db, "b") {
		t.Fatal("table b must not exist after rollback")
	}
}

func TestMigrateRejectsBadNumbering(t *testing.T) {
	sqlA := []byte("CREATE TABLE a (x INTEGER);")
	cases := map[string]fstest.MapFS{
		"gap":       {"migrations/0001_a.sql": {Data: sqlA}, "migrations/0003_c.sql": {Data: sqlA}},
		"duplicate": {"migrations/0001_a.sql": {Data: sqlA}, "migrations/0001_b.sql": {Data: sqlA}},
		"no number": {"migrations/init.sql": {Data: sqlA}},
	}
	for name, fsys := range cases {
		t.Run(name, func(t *testing.T) {
			db := memDB(t)
			if err := migrate(context.Background(), db, fsys); err == nil {
				t.Fatal("want error")
			}
			if v := userVersion(t, db); v != 0 {
				t.Fatalf("user_version = %d, want 0 (nothing applied)", v)
			}
		})
	}
}

func TestMigrateRejectsDatabaseNewerThanCode(t *testing.T) {
	db := memDB(t)
	if _, err := db.Exec("PRAGMA user_version = 5"); err != nil {
		t.Fatal(err)
	}
	if err := migrate(context.Background(), db, twoMigrations); err == nil {
		t.Fatal("want error: database is at version 5, code only knows 2")
	}
}
