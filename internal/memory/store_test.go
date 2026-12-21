package memory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/platteXDlol/alfred-server/internal/db"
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

func get(t *testing.T, s *Store, f File) Doc {
	t.Helper()
	doc, err := s.Get(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestEmptyWithSmallLimits(t *testing.T) {
	s, _ := newStore(t)
	if d := get(t, s, User); d != (Doc{File: User, Limit: 1375}) {
		t.Errorf("user = %+v", d)
	}
	if d := get(t, s, Notes); d != (Doc{File: Notes, Limit: 2200}) {
		t.Errorf("memory = %+v", d)
	}
}

func TestLimitsFollowMemorySize(t *testing.T) {
	s, d := newStore(t)
	for size, want := range map[string]int{"small": 2200, "medium": 4400, "large": 8800} {
		if _, err := d.Exec("UPDATE settings SET memory_size = ?", size); err != nil {
			t.Fatal(err)
		}
		if got := get(t, s, Notes).Limit; got != want {
			t.Errorf("%s: limit %d, want %d", size, got, want)
		}
	}
}

func TestAddReplaceRemove(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	if _, err := s.Put(ctx, User, "# Bruce"); err != nil {
		t.Fatal(err)
	}
	for _, e := range []string{"Drinks his coffee black.", "- Wakes up at 6:30.", "  Has a test on Friday.  "} {
		if err := s.Add(ctx, User, e); err != nil {
			t.Fatal(err)
		}
	}
	want := "# Bruce\n- Drinks his coffee black.\n- Wakes up at 6:30.\n- Has a test on Friday.\n"
	if got := get(t, s, User); got.Content != want || got.Size != len(want) {
		t.Fatalf("after add = %+v", got)
	}
	if err := s.Replace(ctx, User, "coffee", "Drinks his coffee with milk."); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(ctx, User, "test on Friday"); err != nil {
		t.Fatal(err)
	}
	if got := get(t, s, User).Content; got != "# Bruce\n- Drinks his coffee with milk.\n- Wakes up at 6:30.\n" {
		t.Fatalf("after replace/remove = %q", got)
	}
}

func TestEditErrorsChangeNothing(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	before := "- Likes tea.\n- Likes jazz.\n"
	if _, err := s.Put(ctx, User, before); err != nil {
		t.Fatal(err)
	}
	for name, err := range map[string]error{
		"no match":   s.Remove(ctx, User, "coffee"),
		"empty old":  s.Remove(ctx, User, "  "),
		"ambiguous":  s.Replace(ctx, User, "Likes", "x"),
		"empty":      s.Add(ctx, User, " - "),
		"two lines":  s.Add(ctx, User, "a\nb"),
		"bad target": s.Add(ctx, File("other"), "x"),
	} {
		var want error
		switch name {
		case "no match", "empty old":
			want = ErrNoMatch
		case "ambiguous":
			want = ErrAmbiguous
		case "bad target":
			want = ErrUnknownFile
		default:
			want = ErrInvalidEntry
		}
		if !errors.Is(err, want) {
			t.Errorf("%s: err = %v, want %v", name, err, want)
		}
	}
	if got := get(t, s, User).Content; got != before {
		t.Fatalf("content changed: %q", got)
	}
}

// Given a full file, when the tool adds an entry that does not fit, then it errors and nothing is lost.
func TestFullFileAddErrorsAndKeepsEverything(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	full := strings.Repeat("- An entry of twenty.\n", 100)[:2190] + "\n"
	if _, err := s.Put(ctx, Notes, full); err != nil {
		t.Fatal(err)
	}
	err := s.Add(ctx, Notes, "One more thing to remember.")
	var tl *TooLargeError
	if !errors.As(err, &tl) || tl.File != Notes || tl.Limit != 2200 || tl.Size <= 2200 {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(err.Error(), "MEMORY.md") {
		t.Errorf("message = %q", err.Error())
	}
	if got := get(t, s, Notes).Content; got != full {
		t.Fatal("content changed")
	}
}

// A lowered limit deletes nothing: the file is still there, it cannot grow, but it can shrink.
func TestLoweredLimitKeepsFileAndOnlyShrinks(t *testing.T) {
	s, d := newStore(t)
	ctx := context.Background()
	if _, err := d.Exec("UPDATE settings SET memory_size = 'large'"); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for i := range 100 {
		fmt.Fprintf(&b, "- Note %03d, worth keeping in mind.\n", i)
	}
	big := b.String()
	if _, err := s.Put(ctx, Notes, big); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec("UPDATE settings SET memory_size = 'small'"); err != nil {
		t.Fatal(err)
	}
	if got := get(t, s, Notes); got.Content != big || got.Size != len(big) || got.Limit != 2200 {
		t.Fatalf("after lowering = size %d limit %d", got.Size, got.Limit)
	}
	var tl *TooLargeError
	if err := s.Add(ctx, Notes, "x"); !errors.As(err, &tl) {
		t.Fatalf("add over the limit: err = %v", err)
	}
	if _, err := s.Put(ctx, Notes, big+"- x\n"); !errors.As(err, &tl) {
		t.Fatalf("put that grows: err = %v", err)
	}
	if err := s.Remove(ctx, Notes, "Note 099"); err != nil {
		t.Fatalf("remove that shrinks: %v", err)
	}
	shorter := strings.TrimSuffix(big, "- Note 099, worth keeping in mind.\n")
	if doc, err := s.Put(ctx, Notes, shorter[:len(shorter)-35]); err != nil || doc.Size >= len(shorter) {
		t.Fatalf("put that shrinks: %v", err)
	}
}

func TestPutTooLarge(t *testing.T) {
	s, _ := newStore(t)
	_, err := s.Put(context.Background(), User, strings.Repeat("a", 1376))
	var tl *TooLargeError
	if !errors.As(err, &tl) || tl.Size != 1376 || tl.Limit != 1375 {
		t.Fatalf("err = %v", err)
	}
	if get(t, s, User).Content != "" {
		t.Fatal("saved anyway")
	}
}
