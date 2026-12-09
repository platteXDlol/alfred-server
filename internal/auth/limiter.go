package auth

import (
	"sync"
	"time"
)

const (
	// MaxFailures failed logins within FailureWindow block a client until the window ends.
	MaxFailures   = 10
	FailureWindow = 15 * time.Minute
)

// Limiter counts failed logins per client key (the client IP), in memory.
// shortcut: counts are lost on restart and behind a reverse proxy all clients share
// the proxy's IP; trust X-Forwarded-For once the deploy setup is fixed.
type Limiter struct {
	mu       sync.Mutex
	failures map[string]failures
	now      func() time.Time
}

type failures struct {
	start time.Time // first failure of the current window
	count int
}

// NewLimiter returns an empty Limiter.
func NewLimiter() *Limiter {
	return &Limiter{failures: map[string]failures{}, now: time.Now}
}

// Allowed reports whether key may try to log in.
func (l *Limiter) Allowed(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	f, ok := l.failures[key]
	return !ok || l.expired(f) || f.count < MaxFailures
}

// Fail records a failed login of key.
func (l *Limiter) Fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for k, f := range l.failures { // keep the map small
		if l.expired(f) {
			delete(l.failures, k)
		}
	}
	f, ok := l.failures[key]
	if !ok {
		f = failures{start: l.now()}
	}
	f.count++
	l.failures[key] = f
}

// Reset forgets the failures of key (after a successful login).
func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.failures, key)
}

func (l *Limiter) expired(f failures) bool {
	return !l.now().Before(f.start.Add(FailureWindow))
}
