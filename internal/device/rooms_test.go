package device

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/platteXDlol/alfred-server/internal/db"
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

func TestRooms(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()

	if list, err := s.Rooms(ctx); err != nil || list == nil || len(list) != 0 {
		t.Fatalf("Rooms = %#v, %v; want []", list, err)
	}
	living, err := s.CreateRoom(ctx, "Living room")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(living.ID, "room_") || living.Name != "Living room" {
		t.Fatalf("created = %+v", living)
	}
	if _, err := s.CreateRoom(ctx, "Office"); err != nil {
		t.Fatal(err)
	}
	renamed, err := s.RenameRoom(ctx, living.ID, "Lounge")
	if err != nil || renamed != (Room{ID: living.ID, Name: "Lounge"}) {
		t.Fatalf("RenameRoom = %+v, %v", renamed, err)
	}
	list, err := s.Rooms(ctx)
	if err != nil || len(list) != 2 || list[0] != renamed || list[1].Name != "Office" {
		t.Fatalf("Rooms = %+v, %v", list, err)
	}
	if err := s.DeleteRoom(ctx, living.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteRoom(ctx, living.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second DeleteRoom = %v, want ErrNotFound", err)
	}
	if _, err := s.RenameRoom(ctx, "room_missing", "X"); !errors.Is(err, ErrNotFound) {
		t.Errorf("RenameRoom unknown = %v, want ErrNotFound", err)
	}
}

// Rooms created within the same millisecond keep their creation order (not the random id order).
func TestRoomsKeepCreationOrderWithinOneMillisecond(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	var want []string
	for i := range 20 {
		r, err := s.CreateRoom(ctx, fmt.Sprintf("Room %02d", i))
		if err != nil {
			t.Fatal(err)
		}
		want = append(want, r.ID)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE room SET created_at = '2026-12-21T12:00:00.000Z'"); err != nil {
		t.Fatal(err)
	}
	list, err := s.Rooms(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range list {
		got = append(got, r.ID)
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("order = %v, want creation order %v", got, want)
	}
}
