package id

import (
	"regexp"
	"testing"
)

func TestNew(t *testing.T) {
	format := regexp.MustCompile(`^room_[a-z2-7]{12}$`)
	seen := map[string]bool{}
	for range 1000 {
		got := New("room")
		if !format.MatchString(got) {
			t.Fatalf("New(\"room\") = %q, want prefix_ + 12 base32 chars", got)
		}
		if seen[got] {
			t.Fatalf("duplicate id %q", got)
		}
		seen[got] = true
	}
}
