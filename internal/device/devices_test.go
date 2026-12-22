package device

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"
)

// clock lets tests move time forward.
func clock(s *Store) *time.Time {
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	return &now
}

func pair(t *testing.T, s *Store, code string) (Device, string) {
	t.Helper()
	d, token, err := s.Pair(context.Background(), code, "Desk", Desktop)
	if err != nil {
		t.Fatalf("Pair(%q) = %v", code, err)
	}
	return d, token
}

func TestPairingCode(t *testing.T) {
	s := newStore(t)
	now := clock(s)
	pc := s.NewPairingCode()
	if !regexp.MustCompile(`^[0-9]{6}$`).MatchString(pc.Code) || !pc.ExpiresAt.Equal(now.Add(10*time.Minute)) {
		t.Fatalf("code = %+v", pc)
	}
}

// Acceptance (T6): given a used or expired code, then pairing fails.
func TestPairSingleUseAndExpiry(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	now := clock(s)

	d, token := pair(t, s, s.NewPairingCode().Code)
	if !strings.HasPrefix(d.ID, "dev_") || d.Name != "Desk" || d.Type != Desktop || d.RoomID != nil || d.Online || d.LastSeenAt != nil {
		t.Fatalf("device = %+v", d)
	}
	if len(token) < 40 {
		t.Fatalf("token %q too short", token)
	}
	var stored string
	if err := s.db.QueryRow("SELECT token_hash FROM device WHERE id = ?", d.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if sum := sha256.Sum256([]byte(token)); stored != hex.EncodeToString(sum[:]) {
		t.Fatalf("token_hash = %q, want SHA-256 of the token", stored)
	}

	used := s.NewPairingCode().Code
	pair(t, s, used)
	if _, _, err := s.Pair(ctx, used, "Again", Phone); !errors.Is(err, ErrInvalidCode) {
		t.Errorf("used code: err = %v, want ErrInvalidCode", err)
	}

	expired := s.NewPairingCode().Code
	*now = now.Add(10 * time.Minute)
	if _, _, err := s.Pair(ctx, expired, "Late", Phone); !errors.Is(err, ErrInvalidCode) {
		t.Errorf("expired code: err = %v, want ErrInvalidCode", err)
	}

	old := s.NewPairingCode().Code
	newer := s.NewPairingCode().Code
	if old != newer {
		if _, _, err := s.Pair(ctx, old, "Old", Phone); !errors.Is(err, ErrInvalidCode) {
			t.Errorf("replaced code: err = %v, want ErrInvalidCode", err)
		}
	}
	pair(t, s, newer)

	if _, _, err := s.Pair(ctx, "", "None", Phone); !errors.Is(err, ErrInvalidCode) {
		t.Errorf("no open code: err = %v, want ErrInvalidCode", err)
	}
}

func TestPairWrongCodesKillTheCode(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	clock(s)
	wrong := func(code string) string { // a 6-digit code that is not code
		if code == "000000" {
			return "000001"
		}
		return "000000"
	}

	code := s.NewPairingCode().Code
	for range maxMisses - 1 {
		if _, _, err := s.Pair(ctx, wrong(code), "X", Phone); !errors.Is(err, ErrInvalidCode) {
			t.Fatalf("wrong code: err = %v", err)
		}
	}
	pair(t, s, code) // 9 misses: the code still works

	code = s.NewPairingCode().Code // a new code starts counting from zero
	for range maxMisses {
		_, _, _ = s.Pair(ctx, wrong(code), "X", Phone)
	}
	if _, _, err := s.Pair(ctx, code, "X", Phone); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("after %d misses: err = %v, want ErrInvalidCode", maxMisses, err)
	}
}

func TestDevices(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	clock(s)

	if list, err := s.Devices(ctx); err != nil || list == nil || len(list) != 0 {
		t.Fatalf("Devices = %#v, %v; want []", list, err)
	}
	d, _ := pair(t, s, s.NewPairingCode().Code)
	room, err := s.CreateRoom(ctx, "Office")
	if err != nil {
		t.Fatal(err)
	}

	d, err = s.UpdateDevice(ctx, d.ID, Patch{Name: new("Desk PC"), SetRoom: true, RoomID: &room.ID})
	if err != nil || d.Name != "Desk PC" || d.RoomID == nil || *d.RoomID != room.ID {
		t.Fatalf("UpdateDevice = %+v, %v", d, err)
	}
	d, err = s.UpdateDevice(ctx, d.ID, Patch{Name: new("Desk")}) // room stays
	if err != nil || d.RoomID == nil {
		t.Fatalf("rename only = %+v, %v", d, err)
	}
	if _, err := s.UpdateDevice(ctx, d.ID, Patch{SetRoom: true, RoomID: new("room_missing")}); !errors.Is(err, ErrUnknownRoom) {
		t.Errorf("unknown room: err = %v, want ErrUnknownRoom", err)
	}
	if _, err := s.UpdateDevice(ctx, "dev_missing", Patch{Name: new("X")}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown device: err = %v, want ErrNotFound", err)
	}

	// Deleting the room leaves the device without a room.
	if err := s.DeleteRoom(ctx, room.ID); err != nil {
		t.Fatal(err)
	}
	list, err := s.Devices(ctx)
	if err != nil || len(list) != 1 || list[0].RoomID != nil || list[0].Name != "Desk" {
		t.Fatalf("Devices after room delete = %+v, %v", list, err)
	}

	d, err = s.UpdateDevice(ctx, d.ID, Patch{SetRoom: true}) // null = no room
	if err != nil || d.RoomID != nil {
		t.Fatalf("clear room = %+v, %v", d, err)
	}

	if err := s.RevokeDevice(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeDevice(ctx, d.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second RevokeDevice = %v, want ErrNotFound", err)
	}
}

func TestValidType(t *testing.T) {
	for _, ok := range []string{"browser", "desktop", "phone", "hologram", "satellite"} {
		if !ValidType(ok) {
			t.Errorf("ValidType(%q) = false", ok)
		}
	}
	if ValidType("toaster") || ValidType("") {
		t.Error("ValidType accepted an unknown type")
	}
}

func TestDeviceByTokenAndSeen(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	now := clock(s)
	d, token := pair(t, s, s.NewPairingCode().Code)

	got, err := s.DeviceByToken(ctx, token)
	if err != nil || got.ID != d.ID {
		t.Fatalf("DeviceByToken = %+v, %v", got, err)
	}
	for _, bad := range []string{"", "wrong", token + "x"} {
		if _, err := s.DeviceByToken(ctx, bad); !errors.Is(err, ErrNotFound) {
			t.Errorf("DeviceByToken(%q) = %v, want ErrNotFound", bad, err)
		}
	}

	*now = now.Add(90 * time.Second)
	if err := s.Seen(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.device(ctx, d.ID); got.LastSeenAt == nil || *got.LastSeenAt != "2026-12-11T10:01:30.000Z" {
		t.Fatalf("lastSeenAt = %v", got.LastSeenAt)
	}

	// A revoked device's token stops working.
	if err := s.RevokeDevice(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeviceByToken(ctx, token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked token: err = %v", err)
	}
}

// Devices paired within the same millisecond keep their pairing order (not the random id order).
func TestDevicesKeepPairingOrderWithinOneMillisecond(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	var want []string
	for range 20 {
		d, _ := pair(t, s, s.NewPairingCode().Code)
		want = append(want, d.ID)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE device SET created_at = '2026-12-21T12:00:00.000Z'"); err != nil {
		t.Fatal(err)
	}
	list, err := s.Devices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, d := range list {
		got = append(got, d.ID)
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("order = %v, want pairing order %v", got, want)
	}
}
