package auth

import (
	"strings"
	"testing"
	"time"
)

func TestHashAndVerifyPassword(t *testing.T) {
	encoded, err := hashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(encoded, "$argon2id$v=19$m=65536,t=1,p=4$") {
		t.Fatalf("encoded = %q, want argon2id PHC string", encoded)
	}
	if strings.Contains(encoded, "correct horse") {
		t.Fatal("hash contains the password")
	}
	if !verifyPassword("correct horse battery", encoded) {
		t.Error("correct password rejected")
	}
	if verifyPassword("wrong horse battery", encoded) {
		t.Error("wrong password accepted")
	}

	again, err := hashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if again == encoded {
		t.Error("same password must get a different salt")
	}
}

func TestVerifyPasswordRejectsMalformedHash(t *testing.T) {
	for _, encoded := range []string{"", "plain", "$argon2id$v=19$m=x,t=1,p=4$AAAA$AAAA", "$scrypt$v=19$m=65536,t=1,p=4$AAAA$AAAA"} {
		if verifyPassword("anything", encoded) {
			t.Errorf("verifyPassword accepted %q", encoded)
		}
	}
}

// Each argon2 run takes 64 MiB, so parallel runs are capped to bound memory.
func TestArgonRunsAreCapped(t *testing.T) {
	for range cap(argonSlots) {
		argonSlots <- struct{}{}
	}
	done := make(chan struct{})
	go func() {
		_, _ = hashPassword(pw)
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("hashPassword ran although all slots were taken")
	case <-time.After(200 * time.Millisecond):
	}
	<-argonSlots // free one slot
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("hashPassword did not run after a slot was freed")
	}
	for range cap(argonSlots) - 1 {
		<-argonSlots
	}
}
