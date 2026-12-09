// Package secretkey loads the key that encrypts stored secrets (e.g. provider API keys).
package secretkey

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Load returns the 32-byte key from dataDir/secret.key, creating it on first use.
// An existing file is never overwritten: losing the key makes stored secrets unreadable.
func Load(dataDir string) ([]byte, error) {
	file := filepath.Join(dataDir, "secret.key")
	b, err := os.ReadFile(file) //nolint:gosec // G304: path is built from the configured data dir
	if errors.Is(err, fs.ErrNotExist) {
		return create(file)
	}
	if err != nil {
		return nil, err
	}
	key, err := hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(key) != 32 {
		return nil, fmt.Errorf("%s must hold 64 hex characters; restore it from a backup", file)
	}
	return key, nil
}

func create(file string) ([]byte, error) {
	key := make([]byte, 32)
	_, _ = rand.Read(key) // crypto/rand.Read never fails (Go ≥ 1.24)
	// O_EXCL: if another process created the file meanwhile, fail instead of replacing it.
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304: see Load
	if err != nil {
		return nil, fmt.Errorf("create %s: %w", file, err)
	}
	if _, err := f.WriteString(hex.EncodeToString(key) + "\n"); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("write %s: %w", file, err)
	}
	// Sync before use: a key lost in a crash would make stored secrets unreadable.
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("write %s: %w", file, err)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("write %s: %w", file, err)
	}
	return key, nil
}
