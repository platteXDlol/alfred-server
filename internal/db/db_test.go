package db

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"testing/fstest"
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
	if v := userVersion(t, d); v != 15 {
		t.Fatalf("user_version = %d, want 15", v)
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

// T26: the single custom text of T21 becomes a saved personality "Custom" and stays the chosen one
// (customId is kept with the other presets, so switching back to custom finds it).
func TestMigrationMovesCustomText(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		preset, text string
		saved        bool
		wantPreset   string
		wantChosen   bool
	}{
		{"custom", "A pirate.", true, "custom", true},
		{"friendly", "A pirate.", true, "friendly", true},
		{"butler", "  ", false, "butler", false},
	} {
		d := memDB(t)
		if _, err := d.Exec("PRAGMA foreign_keys = ON"); err != nil {
			t.Fatal(err)
		}
		before := fstest.MapFS{}
		for i := 1; i <= 13; i++ {
			name, _ := fs.Glob(migrations, fmt.Sprintf("migrations/%04d_*.sql", i))
			data, _ := fs.ReadFile(migrations, name[0])
			before[name[0]] = &fstest.MapFile{Data: data}
		}
		if err := migrate(ctx, d, before); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Exec("UPDATE settings SET personality_preset = ?, personality_text = ?", tc.preset, tc.text); err != nil {
			t.Fatal(err)
		}
		if err := migrate(ctx, d, migrations); err != nil {
			t.Fatal(err)
		}
		var n int
		var name, text sql.NullString
		_ = d.QueryRow("SELECT count(*), max(name), max(text) FROM personality").Scan(&n, &name, &text)
		var preset string
		var active sql.NullString
		if err := d.QueryRow("SELECT personality_preset, personality_id FROM settings").Scan(&preset, &active); err != nil {
			t.Fatal(err)
		}
		if tc.saved != (n == 1) || (tc.saved && (name.String != "Custom" || text.String != tc.text)) ||
			preset != tc.wantPreset || active.Valid != tc.wantChosen {
			t.Errorf("%s/%q: %d saved (%v %v), preset %s, active %v", tc.preset, tc.text, n, name, text, preset, active)
		}
	}
}
