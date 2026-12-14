// Package auth manages the single owner account and its login sessions.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

const (
	// MinPasswordLength is the contract's minimum password length in characters.
	MinPasswordLength = 10
	// SessionTTL is how long a session lives without being used.
	SessionTTL = 30 * 24 * time.Hour
	// refreshInterval limits how often a used session is extended (one DB write per day).
	refreshInterval = 24 * time.Hour
	timeFormat      = "2006-01-02T15:04:05.000Z" // same as the schema's strftime defaults
)

var (
	ErrSetupDone          = errors.New("setup is already done")
	ErrInvalidCredentials = errors.New("wrong username or password")
	ErrNoSession          = errors.New("no valid session")
	ErrWrongPassword      = errors.New("current password is wrong")
	ErrNoOwner            = errors.New("no owner account yet; run setup first")
)

// Service implements setup, login and sessions on the database.
type Service struct {
	db  *sql.DB
	now func() time.Time

	mu       sync.Mutex
	watchers map[*watcher]struct{} // live connections that end with their session
}

type watcher struct {
	hash   string
	cancel context.CancelCauseFunc
}

// New returns a Service using db (opened with internal/db).
func New(db *sql.DB) *Service {
	return &Service{db: db, now: time.Now, watchers: map[*watcher]struct{}{}}
}

// SessionContext returns a context that ends with cause ErrNoSession when the session of
// token is logged out or ended by a password change. Call stop when the connection ends.
// shortcut: idle expiry (SessionTTL) does not end it; a socket outlives an unused session.
func (s *Service) SessionContext(ctx context.Context, token string) (_ context.Context, stop func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	w := &watcher{hash: hashToken(token), cancel: cancel}
	s.mu.Lock()
	s.watchers[w] = struct{}{}
	s.mu.Unlock()
	// Checked after registering, so a logout in between cannot be missed.
	if _, _, err := s.Session(ctx, token); err != nil {
		cancel(err)
	}
	return ctx, func() {
		s.mu.Lock()
		delete(s.watchers, w)
		s.mu.Unlock()
		cancel(context.Canceled)
	}
}

// endSessions ends the contexts of every session hash that matches.
func (s *Service) endSessions(match func(hash string) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for w := range s.watchers {
		if match(w.hash) {
			w.cancel(ErrNoSession)
			delete(s.watchers, w)
		}
	}
}

// SetupRequired reports whether the owner account still has to be created.
func (s *Service) SetupRequired(ctx context.Context) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM owner").Scan(&n)
	return n == 0, err
}

// Setup creates the owner account and returns a new session token.
// It returns ErrSetupDone if the account already exists.
func (s *Service) Setup(ctx context.Context, username, password string) (string, error) {
	// Cheap check first, so requests after setup cost no argon2 run.
	required, err := s.SetupRequired(ctx)
	if err != nil {
		return "", err
	}
	if !required {
		return "", ErrSetupDone
	}
	hash, err := hashPassword(password)
	if err != nil {
		return "", err
	}
	res, err := s.db.ExecContext(ctx,
		"INSERT INTO owner (id, username, password_hash) VALUES (1, ?, ?) ON CONFLICT (id) DO NOTHING",
		strings.TrimSpace(username), hash)
	if err != nil {
		return "", fmt.Errorf("create owner: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return "", err
	}
	if n == 0 { // a parallel setup won the race
		return "", ErrSetupDone
	}
	return s.newSession(ctx)
}

// dummyHash is verified when there is no owner, so a failed login takes as long either way.
var dummyHash = sync.OnceValue(func() string {
	h, _ := hashPassword("no owner account exists")
	return h
})

// Login checks the credentials and returns a new session token, or ErrInvalidCredentials.
func (s *Service) Login(ctx context.Context, username, password string) (string, error) {
	name, hash, err := s.owner(ctx)
	if errors.Is(err, ErrNoOwner) {
		hash = dummyHash()
	} else if err != nil {
		return "", err
	}
	// Always verify first, so timing does not reveal whether the username is right.
	if !verifyPassword(password, hash) || err != nil || strings.TrimSpace(username) != name {
		return "", ErrInvalidCredentials
	}
	return s.newSession(ctx)
}

// Session returns the owner's username for a valid token, or ErrNoSession.
// A session used more than a day after its last extension is extended to SessionTTL;
// refreshed is then true, so the caller can renew the cookie.
func (s *Service) Session(ctx context.Context, token string) (username string, refreshed bool, err error) {
	var expires string
	err = s.db.QueryRowContext(ctx,
		"SELECT o.username, s.expires_at FROM session s, owner o WHERE s.token_hash = ?",
		hashToken(token)).Scan(&username, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, ErrNoSession
	}
	if err != nil {
		return "", false, err
	}
	expiresAt, err := time.Parse(timeFormat, expires)
	if err != nil {
		return "", false, fmt.Errorf("session expiry %q: %w", expires, err)
	}
	now := s.now()
	if !now.Before(expiresAt) {
		return "", false, ErrNoSession
	}
	if expiresAt.Sub(now) > SessionTTL-refreshInterval {
		return username, false, nil
	}
	_, err = s.db.ExecContext(ctx, "UPDATE session SET expires_at = ? WHERE token_hash = ?",
		s.format(now.Add(SessionTTL)), hashToken(token))
	if err != nil {
		return "", false, fmt.Errorf("extend session: %w", err)
	}
	return username, true, nil
}

// Logout ends the session of token; an unknown token is not an error.
func (s *Service) Logout(ctx context.Context, token string) error {
	hash := hashToken(token)
	if _, err := s.db.ExecContext(ctx, "DELETE FROM session WHERE token_hash = ?", hash); err != nil {
		return err
	}
	s.endSessions(func(h string) bool { return h == hash })
	return nil
}

// ChangePassword sets a new password if current is right (else ErrWrongPassword)
// and ends all sessions except the one of token.
func (s *Service) ChangePassword(ctx context.Context, token, current, next string) error {
	_, hash, err := s.owner(ctx)
	if err != nil {
		return err
	}
	if !verifyPassword(current, hash) {
		return ErrWrongPassword
	}
	return s.setPassword(ctx, next, hashToken(token))
}

// ResetPassword sets a new password without the old one (CLI recovery), ends all
// sessions and returns the username. It returns ErrNoOwner before setup.
func (s *Service) ResetPassword(ctx context.Context, next string) (string, error) {
	name, _, err := s.owner(ctx)
	if err != nil {
		return "", err
	}
	return name, s.setPassword(ctx, next, "")
}

// setPassword stores a new password hash and deletes every session except keepHash.
func (s *Service) setPassword(ctx context.Context, password, keepHash string) error {
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit
	if _, err := tx.ExecContext(ctx, "UPDATE owner SET password_hash = ?, updated_at = ? WHERE id = 1",
		hash, s.format(s.now())); err != nil {
		return fmt.Errorf("update password: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM session WHERE token_hash != ?", keepHash); err != nil {
		return fmt.Errorf("end sessions: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.endSessions(func(h string) bool { return h != keepHash })
	return nil
}

func (s *Service) owner(ctx context.Context) (username, passwordHash string, err error) {
	err = s.db.QueryRowContext(ctx, "SELECT username, password_hash FROM owner WHERE id = 1").Scan(&username, &passwordHash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNoOwner
	}
	return username, passwordHash, err
}

// newSession stores a new session and returns its token (32 random bytes, base64url).
func (s *Service) newSession(ctx context.Context) (string, error) {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // crypto/rand.Read never fails (Go ≥ 1.24)
	token := base64.RawURLEncoding.EncodeToString(b)
	now := s.now()
	if _, err := s.db.ExecContext(ctx, "DELETE FROM session WHERE expires_at <= ?", s.format(now)); err != nil {
		return "", fmt.Errorf("delete expired sessions: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, "INSERT INTO session (token_hash, expires_at) VALUES (?, ?)",
		hashToken(token), s.format(now.Add(SessionTTL))); err != nil {
		return "", fmt.Errorf("create session: %w", err)
	}
	return token, nil
}

func (s *Service) format(t time.Time) string { return t.UTC().Format(timeFormat) }

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
