package turns

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/platteXDlol/alfred-server/internal/db"
	"github.com/platteXDlol/alfred-server/internal/turn"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	d, err := db.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return NewStore(d)
}

func rec(start time.Time, text string) turn.Record {
	return turn.Record{StartedAt: start, Path: turn.PathFullModel, Transcript: text,
		SpeechToText: 230 * time.Millisecond, FirstToken: 610400 * time.Microsecond, FirstAudio: 940 * time.Millisecond, Total: 4120 * time.Millisecond}
}

func TestAddAndList(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	if err := s.Add(ctx, "dev_desktop", rec(now.Add(-time.Minute), "How long do I boil an egg?")); err != nil {
		t.Fatal(err)
	}
	ha := turn.Record{StartedAt: now, Path: turn.PathHomeAssistant, Transcript: "Lights on", SpeechToText: 210 * time.Millisecond, Total: 480 * time.Millisecond}
	if err := s.Add(ctx, "dev_kitchen", ha); err != nil {
		t.Fatal(err)
	}
	// No route answered → not stored.
	if err := s.Add(ctx, "dev_kitchen", turn.Record{StartedAt: now, Total: time.Second}); err != nil {
		t.Fatal(err)
	}
	got, err := s.List(ctx, 50)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(got)
	var plain []map[string]any
	_ = json.Unmarshal(b, &plain)
	if len(plain) != 2 {
		t.Fatalf("turns = %s", b)
	}
	newest, older := plain[0], plain[1]
	if newest["deviceId"] != "dev_kitchen" || newest["path"] != "home-assistant-intent" || newest["transcript"] != "Lights on" ||
		newest["startedAt"] != now.Format(time.RFC3339Nano) || len(newest["id"].(string)) != len("turn_")+12 {
		t.Errorf("newest = %v", newest)
	}
	// Missing stages are omitted, not 0 (contract).
	if want := "map[speechToText:210 total:480]"; fmt.Sprint(newest["timingsMs"]) != want {
		t.Errorf("HA timings = %v, want %s", newest["timingsMs"], want)
	}
	if want := "map[firstAudio:940 firstToken:610 speechToText:230 total:4120]"; fmt.Sprint(older["timingsMs"]) != want {
		t.Errorf("full-model timings = %v, want %s", older["timingsMs"], want)
	}
	if got, _ := s.List(ctx, 1); len(got) != 1 || got[0].DeviceID != "dev_kitchen" {
		t.Errorf("limit 1 = %+v", got)
	}
}

// Decided: at most 1000 turns and none older than 30 days.
func TestPruning(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	if err := s.Add(ctx, "dev", rec(now.Add(-31*24*time.Hour), "old")); err != nil {
		t.Fatal(err)
	}
	if err := s.Add(ctx, "dev", rec(now.Add(-29*24*time.Hour), "recent")); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.List(ctx, 200); len(got) != 1 || got[0].Transcript != "recent" {
		t.Fatalf("after age pruning: %+v", got)
	}

	// Fill up in one transaction (1000 single Adds take ~30 s of disk syncs), then Add the rest.
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := range MaxTurns {
		if _, err := tx.Exec("INSERT INTO turn (id, device_id, started_at, path, transcript) VALUES (?, 'dev', ?, 'full-model', 'n')",
			fmt.Sprint("turn_fill", i), now.Add(time.Duration(i)*time.Second).Format(timeFormat)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	for i := MaxTurns; i < MaxTurns+5; i++ {
		if err := s.Add(ctx, "dev", rec(now.Add(time.Duration(i)*time.Second), "n")); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM turn").Scan(&n); err != nil || n != MaxTurns {
		t.Fatalf("stored %d turns (%v), want %d", n, err, MaxTurns)
	}
	if got, _ := s.List(ctx, 1); !got[0].StartedAt.Equal(now.Add(time.Duration(MaxTurns+4) * time.Second)) {
		t.Fatalf("newest kept = %v", got[0].StartedAt)
	}
	if MaxTurns != 1000 || MaxAge != 30*24*time.Hour {
		t.Fatalf("limits %d %s; decided: 1000 turns, 30 days", MaxTurns, MaxAge)
	}
}
