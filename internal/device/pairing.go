package device

import (
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"math/big"
	"time"
)

const (
	// PairingCodeTTL is how long a pairing code works.
	PairingCodeTTL = 10 * time.Minute
	// maxMisses wrong codes drop the open code, so guessing 6 digits is hopeless.
	maxMisses = 10
)

// ErrInvalidCode means the pairing code is unknown, used, replaced or expired.
var ErrInvalidCode = errors.New("invalid pairing code")

// PairingCode is a short-lived single-use code (contract: PairingCode).
type PairingCode struct {
	Code      string    `json:"code"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// pairingCode is the one open code. It lives only in memory: after a restart the
// owner creates a new one.
type pairingCode struct {
	PairingCode
	misses int
}

// NewPairingCode creates a 6-digit code valid for PairingCodeTTL and drops the previous one.
func (s *Store) NewPairingCode() PairingCode {
	n, _ := rand.Int(rand.Reader, big.NewInt(1_000_000)) // crypto/rand never fails (Go ≥ 1.24)
	pc := PairingCode{Code: fmt.Sprintf("%06d", n), ExpiresAt: s.now().Add(PairingCodeTTL).UTC()}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.code = pairingCode{PairingCode: pc}
	return pc
}

// useCode consumes the open code if it matches, else counts a miss.
func (s *Store) useCode(code string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.code.Code == "" || !s.now().Before(s.code.ExpiresAt) {
		s.code = pairingCode{}
		return ErrInvalidCode
	}
	if subtle.ConstantTimeCompare([]byte(code), []byte(s.code.Code)) != 1 {
		if s.code.misses++; s.code.misses >= maxMisses {
			s.code = pairingCode{}
		}
		return ErrInvalidCode
	}
	s.code = pairingCode{}
	return nil
}
