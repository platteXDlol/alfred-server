package device

import (
	"context"

	"github.com/platteXDlol/alfred-server/internal/id"
)

// Room groups devices (contract: Room).
type Room struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Rooms returns all rooms ordered by creation.
func (s *Store) Rooms(ctx context.Context) ([]Room, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, name FROM room ORDER BY created_at, rowid") // rowid: insertion order; ids are random
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	list := []Room{}
	for rows.Next() {
		var r Room
		if err := rows.Scan(&r.ID, &r.Name); err != nil {
			return nil, err
		}
		list = append(list, r)
	}
	return list, rows.Err()
}

// CreateRoom stores a new room. The name must be valid.
func (s *Store) CreateRoom(ctx context.Context, name string) (Room, error) {
	r := Room{ID: id.New("room"), Name: name}
	_, err := s.db.ExecContext(ctx, "INSERT INTO room (id, name) VALUES (?, ?)", r.ID, r.Name)
	return r, err
}

// RenameRoom changes the name of a room, or returns ErrNotFound.
func (s *Store) RenameRoom(ctx context.Context, roomID, name string) (Room, error) {
	if err := affected(s.db.ExecContext(ctx, "UPDATE room SET name = ? WHERE id = ?", name, roomID)); err != nil {
		return Room{}, err
	}
	return Room{ID: roomID, Name: name}, nil
}

// DeleteRoom removes a room; its devices keep working without a room (ON DELETE SET NULL).
func (s *Store) DeleteRoom(ctx context.Context, roomID string) error {
	return affected(s.db.ExecContext(ctx, "DELETE FROM room WHERE id = ?", roomID))
}
