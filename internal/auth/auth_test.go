package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/platteXDlol/alfred-server/internal/db"
)

const pw = "correct horse battery"

// newService returns a Service on a fresh database with a controllable clock.
func newService(t *testing.T) (*Service, *time.Time) {
	t.Helper()
	d, err := db.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	s := New(d)
	s.now = func() time.Time { return now }
	return s, &now
}

func mustSetup(t *testing.T, s *Service) string {
	t.Helper()
	token, err := s.Setup(context.Background(), "bruce", pw)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func username(t *testing.T, s *Service, token string) string {
	t.Helper()
	name, _, err := s.Session(context.Background(), token)
	if errors.Is(err, ErrNoSession) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return name
}

func TestSetup(t *testing.T) {
	s, _ := newService(t)
	ctx := context.Background()

	required, err := s.SetupRequired(ctx)
	if err != nil || !required {
		t.Fatalf("SetupRequired = %v, %v; want true", required, err)
	}
	token, err := s.Setup(ctx, "  bruce ", pw)
	if err != nil {
		t.Fatal(err)
	}
	if got := username(t, s, token); got != "bruce" {
		t.Fatalf("session user = %q, want bruce (trimmed)", got)
	}
	if required, _ := s.SetupRequired(ctx); required {
		t.Fatal("SetupRequired after setup")
	}
	if _, err := s.Setup(ctx, "joker", pw); !errors.Is(err, ErrSetupDone) {
		t.Fatalf("second Setup err = %v, want ErrSetupDone", err)
	}
}

func TestLogin(t *testing.T) {
	s, _ := newService(t)
	ctx := context.Background()
	if _, err := s.Login(ctx, "bruce", pw); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("login before setup err = %v, want ErrInvalidCredentials", err)
	}
	mustSetup(t, s)

	for _, c := range []struct{ user, pass string }{{"bruce", "wrong password!"}, {"joker", pw}, {"", ""}} {
		if _, err := s.Login(ctx, c.user, c.pass); !errors.Is(err, ErrInvalidCredentials) {
			t.Errorf("Login(%q, %q) err = %v, want ErrInvalidCredentials", c.user, c.pass, err)
		}
	}
	token, err := s.Login(ctx, " bruce", pw)
	if err != nil {
		t.Fatal(err)
	}
	if got := username(t, s, token); got != "bruce" {
		t.Fatalf("session user = %q", got)
	}
}

func TestSessionUnknownToken(t *testing.T) {
	s, _ := newService(t)
	mustSetup(t, s)
	for _, token := range []string{"", "not-a-token"} {
		if got := username(t, s, token); got != "" {
			t.Errorf("token %q gave user %q", token, got)
		}
	}
}

func TestSessionStoresOnlyTokenHash(t *testing.T) {
	s, _ := newService(t)
	token := mustSetup(t, s)
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM session WHERE token_hash = ?", token).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatal("raw token found in the database")
	}
}

func TestSessionSlidesAndExpires(t *testing.T) {
	s, now := newService(t)
	ctx := context.Background()
	token := mustSetup(t, s)

	// Within the first day: valid, not extended (keeps DB writes low).
	*now = now.Add(23 * time.Hour)
	if _, refreshed, err := s.Session(ctx, token); err != nil || refreshed {
		t.Fatalf("after 23h: refreshed=%v err=%v; want false, nil", refreshed, err)
	}
	// After a day: extended to 30 days from now.
	*now = now.Add(2 * time.Hour)
	if _, refreshed, err := s.Session(ctx, token); err != nil || !refreshed {
		t.Fatalf("after 25h: refreshed=%v err=%v; want true, nil", refreshed, err)
	}
	// 29 days later it is still valid, because it was extended at 25h.
	*now = now.Add(29 * 24 * time.Hour)
	if got := username(t, s, token); got != "bruce" {
		t.Fatal("session expired although it was extended")
	}
	// 30 days without use: expired.
	*now = now.Add(30*24*time.Hour + time.Second)
	if got := username(t, s, token); got != "" {
		t.Fatal("session still valid after 30 days without use")
	}
}

func TestLogout(t *testing.T) {
	s, _ := newService(t)
	ctx := context.Background()
	token := mustSetup(t, s)
	other, err := s.Login(ctx, "bruce", pw)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Logout(ctx, token); err != nil {
		t.Fatal(err)
	}
	if username(t, s, token) != "" {
		t.Fatal("session valid after logout")
	}
	if username(t, s, other) != "bruce" {
		t.Fatal("logout ended another session")
	}
}

func TestChangePassword(t *testing.T) {
	s, _ := newService(t)
	ctx := context.Background()
	current := mustSetup(t, s)
	other, err := s.Login(ctx, "bruce", pw)
	if err != nil {
		t.Fatal(err)
	}

	if err := s.ChangePassword(ctx, current, "wrong password!", "a brand new password"); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("err = %v, want ErrWrongPassword", err)
	}
	if err := s.ChangePassword(ctx, current, pw, "a brand new password"); err != nil {
		t.Fatal(err)
	}
	if username(t, s, current) != "bruce" {
		t.Error("password change ended the current session")
	}
	if username(t, s, other) != "" {
		t.Error("password change kept another session")
	}
	if _, err := s.Login(ctx, "bruce", pw); !errors.Is(err, ErrInvalidCredentials) {
		t.Error("old password still works")
	}
	if _, err := s.Login(ctx, "bruce", "a brand new password"); err != nil {
		t.Errorf("new password: %v", err)
	}
}

func TestResetPassword(t *testing.T) {
	s, _ := newService(t)
	ctx := context.Background()
	if _, err := s.ResetPassword(ctx, "a brand new password"); !errors.Is(err, ErrNoOwner) {
		t.Fatalf("before setup err = %v, want ErrNoOwner", err)
	}
	token := mustSetup(t, s)
	name, err := s.ResetPassword(ctx, "a brand new password")
	if err != nil || name != "bruce" {
		t.Fatalf("ResetPassword = %q, %v", name, err)
	}
	if username(t, s, token) != "" {
		t.Error("reset kept a session")
	}
	if _, err := s.Login(ctx, "bruce", "a brand new password"); err != nil {
		t.Errorf("new password: %v", err)
	}
}

func TestConcurrentSetupCreatesOneOwner(t *testing.T) {
	s, _ := newService(t)
	ctx := context.Background()
	errs := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := s.Setup(ctx, "bruce", pw)
			errs <- err
		}()
	}
	var ok, done int
	for range 2 {
		switch err := <-errs; {
		case err == nil:
			ok++
		case errors.Is(err, ErrSetupDone):
			done++
		default:
			t.Fatal(err)
		}
	}
	var sessions int
	if err := s.db.QueryRow("SELECT count(*) FROM session").Scan(&sessions); err != nil {
		t.Fatal(err)
	}
	if ok != 1 || done != 1 || sessions != 1 {
		t.Fatalf("ok=%d setupDone=%d sessions=%d; want 1 1 1", ok, done, sessions)
	}
}
