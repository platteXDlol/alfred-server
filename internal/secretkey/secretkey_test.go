package secretkey

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadCreatesKeyOnceAndReusesIt(t *testing.T) {
	dir := t.TempDir()
	key, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(key) != 32 {
		t.Fatalf("key length = %d, want 32", len(key))
	}
	info, err := os.Stat(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("secret.key mode = %o, want 600", perm)
	}
	again, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(key, again) {
		t.Fatal("second Load returned a different key")
	}
}

func TestLoadRejectsBrokenKeyAndKeepsIt(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "secret.key")
	if err := os.WriteFile(file, []byte("not hex\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil {
		t.Fatal("want error for a broken key file")
	}
	// Never overwrite: secrets encrypted with the old key would be lost.
	if b, _ := fs.ReadFile(os.DirFS(dir), "secret.key"); string(b) != "not hex\n" {
		t.Fatalf("broken key file was changed to %q", b)
	}
}
