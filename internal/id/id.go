// Package id creates the public IDs of Alfred's records, e.g. "room_7k2m9x4q8p3n".
package id

import (
	"crypto/rand"
	"encoding/base32"
	"strings"
)

var encoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// New returns prefix + "_" + 12 random base32 characters (60 bits), so IDs
// show their type and cannot be guessed or counted.
func New(prefix string) string {
	b := make([]byte, 8) // 64 bits encode to 13 characters; 12 are kept
	_, _ = rand.Read(b)  // crypto/rand.Read never fails (Go ≥ 1.24)
	return prefix + "_" + strings.ToLower(encoding.EncodeToString(b)[:12])
}
