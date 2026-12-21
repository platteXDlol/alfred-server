package voices

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/platteXDlol/alfred-server/internal/db"
)

func newStore(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	d, err := db.Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return NewStore(d, dir), dir
}

// pcm of n seconds of 24 kHz mono 16-bit silence.
func pcm(seconds float64) []byte { return make([]byte, int(seconds*48000)&^1) }

func TestCreateListAudioUpdateDelete(t *testing.T) {
	ctx := context.Background()
	s, dir := newStore(t)
	rec := append(pcm(12.4), 1, 2) // not all zero, so the file content is checked
	v, err := s.Create(ctx, "Butler", "Good evening, sir.", rec)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(v.ID, "voice_") || v.Name != "Butler" || v.ReferenceText != "Good evening, sir." || v.DurationMs != 12400 || v.CreatedAt.IsZero() {
		t.Fatalf("created %+v", v)
	}
	second, err := s.Create(ctx, "Grandma", "", pcm(21))
	if err != nil {
		t.Fatal(err)
	}
	list, err := s.List(ctx)
	if err != nil || len(list) != 2 || list[0].ID != v.ID || list[1].ID != second.ID {
		t.Fatalf("list (oldest first) = %+v, %v", list, err)
	}
	if got, err := s.Audio(ctx, v.ID); err != nil || !bytes.Equal(got, rec) {
		t.Fatalf("audio: %d bytes, %v", len(got), err)
	}

	name, text := "Butler (evening)", "Dinner is served."
	if u, err := s.Update(ctx, v.ID, &name, nil); err != nil || u.Name != name || u.ReferenceText != v.ReferenceText {
		t.Fatalf("rename = %+v, %v", u, err)
	}
	if u, err := s.Update(ctx, v.ID, nil, &text); err != nil || u.ReferenceText != text || u.Name != name {
		t.Fatalf("new text = %+v, %v", u, err)
	}

	if err := s.Delete(ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "voices", v.ID+".pcm")); !os.IsNotExist(err) {
		t.Errorf("recording still on disk: %v", err)
	}
	for _, err := range []error{
		s.Delete(ctx, v.ID),
		func() error { _, err := s.Get(ctx, v.ID); return err }(),
		func() error { _, err := s.Audio(ctx, v.ID); return err }(),
		func() error { _, err := s.Update(ctx, v.ID, &name, nil); return err }(),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("after delete: %v, want ErrNotFound", err)
		}
	}
}

func TestCreateLeavesNoFileWhenTheInsertFails(t *testing.T) {
	ctx := context.Background()
	s, dir := newStore(t)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.Create(cancelled, "Butler", "", pcm(6)); err == nil {
		t.Fatal("create with a cancelled context succeeded")
	}
	if files, _ := os.ReadDir(filepath.Join(dir, "voices")); len(files) != 0 {
		t.Errorf("left %d files behind", len(files))
	}
}
