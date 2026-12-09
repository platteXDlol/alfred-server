package secretbox

import (
	"bytes"
	"strings"
	"testing"
)

func testBox(t *testing.T) *Box {
	t.Helper()
	b, err := New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSealOpen(t *testing.T) {
	b := testBox(t)
	sealed, err := b.Seal("sk-secret-key", "prov_1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(sealed, "v1:") || strings.Contains(sealed, "sk-secret") {
		t.Fatalf("sealed = %q", sealed)
	}
	again, _ := b.Seal("sk-secret-key", "prov_1")
	if again == sealed {
		t.Error("same secret must get a different nonce")
	}
	got, err := b.Open(sealed, "prov_1")
	if err != nil || got != "sk-secret-key" {
		t.Fatalf("Open = %q, %v", got, err)
	}
}

func TestOpenRejects(t *testing.T) {
	b := testBox(t)
	sealed, _ := b.Seal("sk-secret-key", "prov_1")
	other, _ := New(bytes.Repeat([]byte{8}, 32))

	if _, err := b.Open(sealed, "prov_2"); err == nil {
		t.Error("ciphertext moved to another row must not open")
	}
	if _, err := other.Open(sealed, "prov_1"); err == nil {
		t.Error("wrong key must not open")
	}
	for _, bad := range []string{"", "v1:zz:zz", "v2:" + sealed[3:], sealed[:len(sealed)-2]} {
		if _, err := b.Open(bad, "prov_1"); err == nil {
			t.Errorf("Open(%q) succeeded", bad)
		}
	}
}

func TestNewRejectsShortKey(t *testing.T) {
	if _, err := New(make([]byte, 16)); err == nil {
		t.Fatal("want error for a 16-byte key")
	}
}
