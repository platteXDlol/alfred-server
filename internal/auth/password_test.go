package auth

import (
	"strings"
	"testing"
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
