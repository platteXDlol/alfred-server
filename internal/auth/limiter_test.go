package auth

import (
	"testing"
	"time"
)

func TestLimiter(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	l := NewLimiter()
	l.now = func() time.Time { return now }

	for i := range MaxFailures {
		if !l.Allowed("1.2.3.4") {
			t.Fatalf("blocked after %d failures, want %d allowed", i, MaxFailures)
		}
		l.Fail("1.2.3.4")
	}
	if l.Allowed("1.2.3.4") {
		t.Fatalf("allowed after %d failures", MaxFailures)
	}
	if !l.Allowed("5.6.7.8") {
		t.Fatal("other client blocked")
	}

	// The window starts at the first failure; after it ends the client may try again.
	now = now.Add(FailureWindow)
	if !l.Allowed("1.2.3.4") {
		t.Fatal("still blocked after the window")
	}
}

func TestLimiterResetOnSuccess(t *testing.T) {
	l := NewLimiter()
	for range MaxFailures - 1 {
		l.Fail("1.2.3.4")
	}
	l.Reset("1.2.3.4")
	l.Fail("1.2.3.4")
	if !l.Allowed("1.2.3.4") {
		t.Fatal("failures before a successful login must not count")
	}
}

func TestLimiterForgetsOldClients(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	l := NewLimiter()
	l.now = func() time.Time { return now }
	l.Fail("1.2.3.4")
	now = now.Add(FailureWindow)
	l.Fail("5.6.7.8")
	if len(l.failures) != 1 {
		t.Fatalf("limiter keeps %d clients, want 1 (expired ones dropped)", len(l.failures))
	}
}
