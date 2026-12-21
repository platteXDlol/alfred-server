package db

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

func countPersons(t *testing.T, d *sql.DB) int {
	t.Helper()
	var n int
	if err := d.QueryRow("SELECT count(*) FROM person").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Acceptance (T3): empty data dir → migrations run once and one person exists.
func TestOpenEmptyDataDir(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "data") // does not exist yet

	d, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "alfred.db")); err != nil {
		t.Fatalf("alfred.db not created: %v", err)
	}
	if v := userVersion(t, d); v != 12 {
		t.Fatalf("user_version = %d, want 12", v)
	}
	for _, table := range []string{"person", "room", "device", "owner", "session", "provider", "settings", "model_choice", "memory", "conversation", "exchange"} {
		if !tableExists(t, d, table) {
			t.Errorf("table %s missing", table)
		}
	}
	if n := countPersons(t, d); n != 1 {
		t.Fatalf("persons = %d, want 1", n)
	}
	var id string
	if err := d.QueryRow("SELECT id FROM person").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^person_[a-z2-7]{12}$`).MatchString(id) {
		t.Errorf("person id = %q", id)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}

	// Second start: nothing new is created.
	d, err = Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	if n := countPersons(t, d); n != 1 {
		t.Fatalf("after reopen: persons = %d, want 1", n)
	}
	var again string
	if err := d.QueryRow("SELECT id FROM person").Scan(&again); err != nil {
		t.Fatal(err)
	}
	if again != id {
		t.Fatalf("person id changed from %q to %q", id, again)
	}
}

func TestOpenSettings(t *testing.T) {
	d, err := Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()

	var journal string
	var fk, busy int
	if err := d.QueryRow("PRAGMA journal_mode").Scan(&journal); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow("PRAGMA foreign_keys").Scan(&fk); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow("PRAGMA busy_timeout").Scan(&busy); err != nil {
		t.Fatal(err)
	}
	if journal != "wal" || fk != 1 || busy != 5000 {
		t.Fatalf("journal_mode=%s foreign_keys=%d busy_timeout=%d; want wal 1 5000", journal, fk, busy)
	}
}

func TestOpenCreatesPrivateDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	d, err := Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Fatalf("data dir mode = %o, want 700", perm)
	}
}

func TestSchema(t *testing.T) {
	d, err := Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()

	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := d.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	mustExec(`INSERT INTO room (id, name) VALUES ('room_a', 'Living room')`)
	mustExec(`INSERT INTO device (id, name, type, room_id) VALUES ('dev_a', 'Desktop', 'desktop', 'room_a')`)

	if _, err := d.Exec(`INSERT INTO device (id, name, type) VALUES ('dev_b', 'Toaster', 'toaster')`); err == nil {
		t.Error("device type outside the contract enum must be rejected")
	}
	if _, err := d.Exec(`INSERT INTO device (id, name, type, room_id) VALUES ('dev_c', 'X', 'phone', 'room_missing')`); err == nil {
		t.Error("device with unknown room must be rejected (foreign key)")
	}

	// Deleting a room keeps its devices, unassigned.
	mustExec(`DELETE FROM room WHERE id = 'room_a'`)
	var roomID *string
	if err := d.QueryRow(`SELECT room_id FROM device WHERE id = 'dev_a'`).Scan(&roomID); err != nil {
		t.Fatal(err)
	}
	if roomID != nil {
		t.Fatalf("room_id = %q after room delete, want NULL", *roomID)
	}
}

func TestDeviceTokenHashIsUnique(t *testing.T) {
	d, err := Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	ins := "INSERT INTO device (id, name, type, token_hash) VALUES (?, 'x', 'desktop', 'h')"
	if _, err := d.Exec(ins, "dev_a"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ins, "dev_b"); err == nil {
		t.Fatal("duplicate token_hash accepted")
	}
}
