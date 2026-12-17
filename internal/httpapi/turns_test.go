package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/platteXDlol/alfred-server/internal/turn"
	"github.com/platteXDlol/alfred-server/internal/turns"
)

func TestListTurns(t *testing.T) {
	a := newTestAPI(t)
	c := a.loggedIn()

	r := a.do(c, "GET", "/turns", "")
	expect(t, r, http.StatusOK, "")
	if fmt.Sprint(r.list) != "[]" {
		t.Fatalf("empty = %v", r.list)
	}

	store := turns.NewStore(a.db)
	now := time.Now().UTC()
	for i, p := range []turn.Path{turn.PathHomeAssistant, turn.PathFastModel, turn.PathFullModel} {
		rec := turn.Record{StartedAt: now.Add(time.Duration(i) * time.Second), Path: p, Transcript: string(p),
			SpeechToText: 200 * time.Millisecond, FirstToken: 300 * time.Millisecond, Total: time.Second}
		if err := store.Add(context.Background(), "dev_kitchen", rec); err != nil {
			t.Fatal(err)
		}
	}
	r = a.do(c, "GET", "/turns", "") // the contract check validates every turn
	expect(t, r, http.StatusOK, "")
	if len(r.list) != 3 || r.list[0].(map[string]any)["path"] != "full-model" {
		t.Fatalf("turns = %v", r.list)
	}
	if r = a.do(c, "GET", "/turns?limit=2", ""); len(r.list) != 2 {
		t.Fatalf("limit 2: %v", r.list)
	}
	for _, bad := range []string{"0", "201", "x", "1.5"} {
		fieldError(t, a.do(c, "GET", "/turns?limit="+bad, ""), "limit")
	}
	expect(t, a.do(a.client(), "GET", "/turns", ""), http.StatusUnauthorized, "unauthorized")
}
