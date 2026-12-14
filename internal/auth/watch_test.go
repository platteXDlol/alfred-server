package auth

import (
	"context"
	"errors"
	"testing"
)

func ended(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return true
	default:
		return false
	}
}

func TestSessionContextEndsOnLogout(t *testing.T) {
	s, _ := newService(t)
	a := mustSetup(t, s)
	b, err := s.Login(context.Background(), "bruce", pw)
	if err != nil {
		t.Fatal(err)
	}
	ctxA, stopA := s.SessionContext(context.Background(), a)
	defer stopA()
	ctxB, stopB := s.SessionContext(context.Background(), b)
	defer stopB()

	if err := s.Logout(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if !ended(ctxA) || !errors.Is(context.Cause(ctxA), ErrNoSession) {
		t.Errorf("logged-out session still live (cause %v)", context.Cause(ctxA))
	}
	if ended(ctxB) {
		t.Error("logout of one session ended another")
	}
}

func TestSessionContextEndsOnPasswordChange(t *testing.T) {
	s, _ := newService(t)
	a := mustSetup(t, s)
	b, err := s.Login(context.Background(), "bruce", pw)
	if err != nil {
		t.Fatal(err)
	}
	ctxA, stopA := s.SessionContext(context.Background(), a)
	defer stopA()
	ctxB, stopB := s.SessionContext(context.Background(), b)
	defer stopB()

	if err := s.ChangePassword(context.Background(), a, pw, "another good password"); err != nil {
		t.Fatal(err)
	}
	if ended(ctxA) {
		t.Error("the session that changed the password was ended")
	}
	if !ended(ctxB) {
		t.Error("other session still live after a password change")
	}
}

// A session that ended just before the socket registered must not stay live.
func TestSessionContextOfEndedSession(t *testing.T) {
	s, _ := newService(t)
	a := mustSetup(t, s)
	if err := s.Logout(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	ctx, stop := s.SessionContext(context.Background(), a)
	defer stop()
	if !ended(ctx) {
		t.Error("context of an ended session is live")
	}
}

func TestSessionContextStopUnregisters(t *testing.T) {
	s, _ := newService(t)
	a := mustSetup(t, s)
	_, stop := s.SessionContext(context.Background(), a)
	stop()
	s.mu.Lock()
	n := len(s.watchers)
	s.mu.Unlock()
	if n != 0 {
		t.Errorf("%d watchers left after stop", n)
	}
}
