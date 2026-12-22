package device

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"

	"github.com/platteXDlol/alfred-server/internal/id"
)

// Type is the kind of device (contract: DeviceType).
type Type string

const (
	Browser   Type = "browser"
	Desktop   Type = "desktop"
	Phone     Type = "phone"
	Hologram  Type = "hologram"
	Satellite Type = "satellite"
)

// ValidType reports whether t is a known device type.
func ValidType(t string) bool {
	return slices.Contains([]Type{Browser, Desktop, Phone, Hologram, Satellite}, Type(t))
}

// ErrUnknownRoom means a patch names a room that does not exist.
var ErrUnknownRoom = errors.New("unknown room")

// Device is a paired device (contract: Device). Its token is never returned after pairing.
type Device struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Type       Type    `json:"type"`
	RoomID     *string `json:"roomId"`
	Online     bool    `json:"online"`
	LastSeenAt *string `json:"lastSeenAt"`
}

// Patch changes a device; nil fields stay. With SetRoom, RoomID replaces the room (nil = no room).
type Patch struct {
	Name    *string
	SetRoom bool
	RoomID  *string
}

const deviceColumns = "id, name, type, room_id, last_seen_at"

func scanDevice(row interface{ Scan(...any) error }) (Device, error) {
	var d Device // Online is live state; the API fills it from the device connections
	err := row.Scan(&d.ID, &d.Name, &d.Type, &d.RoomID, &d.LastSeenAt)
	return d, err
}

// Devices returns all paired devices ordered by pairing time.
func (s *Store) Devices(ctx context.Context) ([]Device, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+deviceColumns+" FROM device ORDER BY created_at, rowid") // rowid: insertion order; ids are random
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	list := []Device{}
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, d)
	}
	return list, rows.Err()
}

func (s *Store) device(ctx context.Context, deviceID string) (Device, error) {
	d, err := scanDevice(s.db.QueryRowContext(ctx, "SELECT "+deviceColumns+" FROM device WHERE id = ?", deviceID))
	if errors.Is(err, sql.ErrNoRows) {
		return Device{}, ErrNotFound
	}
	return d, err
}

// Pair uses the pairing code and stores a new device. It returns the device and its
// token, which is shown only this once. Name and type must be valid.
func (s *Store) Pair(ctx context.Context, code, name string, typ Type) (Device, string, error) {
	if err := s.useCode(code); err != nil {
		return Device{}, "", err
	}
	b := make([]byte, 32)
	_, _ = rand.Read(b) // crypto/rand.Read never fails (Go ≥ 1.24)
	token := base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(token))
	did := id.New("dev")
	if _, err := s.db.ExecContext(ctx, "INSERT INTO device (id, name, type, token_hash) VALUES (?, ?, ?, ?)",
		did, name, typ, hex.EncodeToString(sum[:])); err != nil {
		return Device{}, "", fmt.Errorf("pair device: %w", err)
	}
	d, err := s.device(ctx, did)
	return d, token, err
}

// UpdateDevice applies patch and returns the changed device.
// It returns ErrNotFound for an unknown device and ErrUnknownRoom for an unknown room.
func (s *Store) UpdateDevice(ctx context.Context, deviceID string, patch Patch) (Device, error) {
	if patch.SetRoom && patch.RoomID != nil {
		err := s.db.QueryRowContext(ctx, "SELECT 1 FROM room WHERE id = ?", *patch.RoomID).Scan(new(int))
		if errors.Is(err, sql.ErrNoRows) {
			return Device{}, ErrUnknownRoom
		}
		if err != nil {
			return Device{}, err
		}
	}
	err := affected(s.db.ExecContext(ctx, `UPDATE device SET
		name = COALESCE(?, name),
		room_id = CASE WHEN ? THEN ? ELSE room_id END
		WHERE id = ?`, patch.Name, patch.SetRoom, patch.RoomID, deviceID))
	if err != nil {
		return Device{}, err
	}
	return s.device(ctx, deviceID)
}

// RevokeDevice deletes a device; its token stops working. Pair it again to use it.
func (s *Store) RevokeDevice(ctx context.Context, deviceID string) error {
	return affected(s.db.ExecContext(ctx, "DELETE FROM device WHERE id = ?", deviceID))
}

// DeviceByToken returns the device a token belongs to, or ErrNotFound (unknown or revoked).
func (s *Store) DeviceByToken(ctx context.Context, token string) (Device, error) {
	sum := sha256.Sum256([]byte(token))
	d, err := scanDevice(s.db.QueryRowContext(ctx, "SELECT "+deviceColumns+" FROM device WHERE token_hash = ?", hex.EncodeToString(sum[:])))
	if errors.Is(err, sql.ErrNoRows) {
		return Device{}, ErrNotFound
	}
	return d, err
}

// Seen sets the device's lastSeenAt to now; a revoked device is ignored.
func (s *Store) Seen(ctx context.Context, deviceID string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE device SET last_seen_at = ? WHERE id = ?",
		s.now().UTC().Format("2006-01-02T15:04:05.000Z"), deviceID)
	return err
}
