package conversations

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/platteXDlol/alfred-server/internal/db"
	"github.com/platteXDlol/alfred-server/internal/turn"
)

func newStore(t *testing.T) (*Store, *sql.DB) {
	t.Helper()
	d, err := db.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return NewStore(d), d
}

// t0 is relative to now: a fixed date would be pruned (90 days) once it is old enough.
var t0 = time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)

func ex(at time.Time, user string) Exchange {
	return Exchange{At: at, Path: turn.PathFullModel, User: user, Answer: "Answer to " + user}
}

func add(t *testing.T, s *Store, device string, e Exchange) {
	t.Helper()
	if err := s.Add(context.Background(), device, 15*time.Minute, e); err != nil {
		t.Fatal(err)
	}
}

func users(es []Exchange) []string {
	var u []string
	for _, e := range es {
		u = append(u, e.User)
	}
	return u
}

// A conversation is per device and ends after the idle window; Current returns it oldest first.
func TestCurrentConversation(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	add(t, s, "dev_kitchen", ex(t0, "old topic"))
	add(t, s, "dev_kitchen", ex(t0.Add(20*time.Minute), "first")) // 20 min silence: new conversation
	add(t, s, "dev_kitchen", ex(t0.Add(30*time.Minute), "second"))
	add(t, s, "dev_office", ex(t0.Add(31*time.Minute), "elsewhere"))

	got, err := s.Current(ctx, "dev_kitchen", t0.Add(40*time.Minute), 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"first", "second"}; !reflect.DeepEqual(users(got), want) {
		t.Fatalf("current = %q, want %q", users(got), want)
	}
	if got, _ := s.Current(ctx, "dev_kitchen", t0.Add(46*time.Minute), 15*time.Minute); len(got) != 0 {
		t.Fatalf("after 16 min silence = %q, want a new conversation", users(got))
	}
	if got, _ := s.Current(ctx, "dev_new", t0, 15*time.Minute); len(got) != 0 {
		t.Fatalf("unknown device = %q", users(got))
	}
}

func TestSourcesAndPathRoundTrip(t *testing.T) {
	s, _ := newStore(t)
	e := ex(t0, "Who won F1?")
	e.Sources = []Source{{Title: "Race report", URL: "https://f1.example/r"}}
	add(t, s, "dev", e)
	add(t, s, "dev", Exchange{At: t0.Add(time.Minute), Path: turn.PathHomeAssistant, User: "Lights on", Answer: "Turned on."})
	got, err := s.Current(context.Background(), "dev", t0.Add(2*time.Minute), 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !reflect.DeepEqual(got[0], e) || got[1].Path != turn.PathHomeAssistant || got[1].Sources != nil {
		t.Fatalf("got %+v", got)
	}
}

// Conversations older than 90 days are pruned when a new exchange is stored.
func TestPruneAfter90Days(t *testing.T) {
	s, _ := newStore(t)
	add(t, s, "dev", ex(time.Now().Add(-91*24*time.Hour), "too old"))
	add(t, s, "dev", ex(time.Now().Add(-89*24*time.Hour), "kept"))
	add(t, s, "dev", ex(time.Now(), "now"))
	all, err := s.All(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range all {
		got = append(got, users(c.Exchanges)...)
	}
	if want := []string{"kept", "now"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after prune = %q, want %q", got, want)
	}
}

func TestAllForExport(t *testing.T) {
	s, _ := newStore(t)
	add(t, s, "dev_a", ex(t0, "one"))
	add(t, s, "dev_a", ex(t0.Add(time.Minute), "two"))
	add(t, s, "dev_b", ex(t0.Add(2*time.Minute), "three"))
	all, err := s.All(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[0].DeviceID != "dev_a" || !all[0].StartedAt.Equal(t0) || len(all[0].Exchanges) != 2 ||
		all[1].DeviceID != "dev_b" || len(all[1].ID) != len("conv_")+12 {
		t.Fatalf("all = %+v", all)
	}
}

// Deleting conversations also deletes the voice turns: they contain what was said.
func TestDeleteAllAlsoDeletesTurns(t *testing.T) {
	s, d := newStore(t)
	add(t, s, "dev", ex(t0, "secret"))
	if _, err := d.Exec(`INSERT INTO turn (id, device_id, started_at, path, transcript) VALUES ('turn_x', 'dev', '2026-12-21T09:00:00.000000000Z', 'full-model', 'secret')`); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"conversation", "exchange", "turn"} {
		var n int
		if err := d.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s: %d rows (%v)", table, n, err)
		}
	}
}

func searchUsers(t *testing.T, s *Store, q string) []string {
	t.Helper()
	hits, err := s.Search(context.Background(), q, 5)
	if err != nil {
		t.Fatalf("Search(%q): %v", q, err)
	}
	var u []string
	for _, h := range hits {
		u = append(u, h.User)
	}
	return u
}

// Past conversations of all devices are found by their words, best match first,
// with the date and the device's name (its ID when the device is gone).
func TestSearch(t *testing.T) {
	s, d := newStore(t)
	if _, err := d.Exec(`INSERT INTO device (id, name, type) VALUES ('dev_kitchen', 'Kitchen', 'satellite')`); err != nil {
		t.Fatal(err)
	}
	add(t, s, "dev_kitchen", Exchange{At: t0, Path: turn.PathFullModel, User: "What is Fisch in English?", Answer: "Fisch is fish, Master."})
	add(t, s, "dev_office", Exchange{At: t0.Add(time.Minute), Path: turn.PathFullModel, User: "Wie spät ist es?", Answer: "Es ist zehn Uhr."})
	add(t, s, "dev_office", Exchange{At: t0.Add(2 * time.Minute), Path: turn.PathFullModel, User: "Fish for dinner?", Answer: "Fisch, Fisch und Fisch: a fine idea."})

	hits, err := s.Search(context.Background(), "fisch", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 || hits[0].User != "Fish for dinner?" || hits[0].Device != "dev_office" ||
		hits[1].Device != "Kitchen" || !hits[1].At.Equal(t0) || !strings.Contains(hits[1].Answer, "Fisch") {
		t.Fatalf("hits = %+v", hits)
	}
	if got := searchUsers(t, s, "spät"); len(got) != 1 || got[0] != "Wie spät ist es?" {
		t.Errorf("umlaut: %q", got)
	}
	for _, q := range []string{`"`, `*`, `fisch NEAR(`, `OR AND NOT`, `{}:^`, ""} {
		_ = searchUsers(t, s, q) // user text never becomes FTS syntax: no error
	}
	if got := searchUsers(t, s, "zebra"); len(got) != 0 {
		t.Errorf("no match: %q", got)
	}
}

func TestSearchLimitAndDeletes(t *testing.T) {
	s, _ := newStore(t)
	for i := range 8 {
		add(t, s, "dev", ex(t0.Add(time.Duration(i)*time.Minute), fmt.Sprint("tea number ", i)))
	}
	if got := searchUsers(t, s, "tea"); len(got) != 5 {
		t.Fatalf("limit: %d hits", len(got))
	}
	add(t, s, "dev", ex(time.Now().Add(-91*24*time.Hour), "ancient tea")) // pruned at once
	if got := searchUsers(t, s, "ancient"); len(got) != 0 {
		t.Fatalf("pruned exchange still found: %q", got)
	}
	if err := s.DeleteAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := searchUsers(t, s, "tea"); len(got) != 0 {
		t.Fatalf("after DeleteAll: %q", got)
	}
}

// T32: the tools a turn used are kept with it, for the model's history.
func TestToolsRoundTrip(t *testing.T) {
	s, _ := newStore(t)
	e := ex(t0, "And eggs")
	e.Tools = []ToolUse{{Name: "todo_list", Args: `{"action":"add"}`, Result: "added"}}
	add(t, s, "dev", e)
	add(t, s, "dev", ex(t0.Add(time.Minute), "Thanks"))
	got, err := s.Current(context.Background(), "dev", t0.Add(2*time.Minute), 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got[0].Tools, e.Tools) || got[1].Tools != nil {
		t.Fatalf("tools = %+v, %+v", got[0].Tools, got[1].Tools)
	}
}
