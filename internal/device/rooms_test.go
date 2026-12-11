package device

import (
	"context"
	"errors"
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
