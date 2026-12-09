// Package secretbox encrypts secrets (e.g. provider API keys) for storage in the database.
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
)

// Box seals and opens secrets with AES-256-GCM.
type Box struct {
	aead cipher.AEAD
}

// New returns a Box for a 32-byte key (from internal/secretkey).
func New(key []byte) (*Box, error) {
	if len(key) != 32 {
		return nil, errors.New("secretbox: key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

// Seal encrypts secret as "v1:<nonce hex>:<ciphertext hex>". owner (e.g. the row id)
// is authenticated but not stored, so the result only opens for the same owner.
func (b *Box) Seal(secret, owner string) (string, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ct := b.aead.Seal(nil, nonce, []byte(secret), []byte(owner))
	return "v1:" + hex.EncodeToString(nonce) + ":" + hex.EncodeToString(ct), nil
}

// Open decrypts a value from Seal for the same owner.
func (b *Box) Open(sealed, owner string) (string, error) {
	version, rest, _ := strings.Cut(sealed, ":")
	nonceHex, ctHex, ok := strings.Cut(rest, ":")
	if version != "v1" || !ok {
		return "", errors.New("secretbox: unknown format")
	}
	nonce, err := hex.DecodeString(nonceHex)
	if err != nil || len(nonce) != b.aead.NonceSize() {
		return "", errors.New("secretbox: bad nonce")
	}
	ct, err := hex.DecodeString(ctHex)
	if err != nil {
		return "", errors.New("secretbox: bad ciphertext")
	}
	pt, err := b.aead.Open(nil, nonce, ct, []byte(owner))
	if err != nil {
		return "", errors.New("secretbox: cannot decrypt (wrong secret.key or tampered data)")
	}
	return string(pt), nil
}
