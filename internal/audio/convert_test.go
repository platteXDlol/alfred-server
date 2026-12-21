package audio

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// clip makes a 6 s tone in the given container with ffmpeg, like an uploaded recording.
func clip(t *testing.T, ext string, args ...string) []byte {
	t.Helper()
	out := filepath.Join(t.TempDir(), "clip."+ext)
	cmd := append([]string{"-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100:duration=6", "-ac", "2"}, args...)
	if b, err := exec.Command("ffmpeg", append(cmd, out)...).CombinedOutput(); err != nil { //nolint:gosec // G204: test input
		t.Fatalf("make %s: %v\n%s", ext, err, b)
	}
	b, err := os.ReadFile(out) //nolint:gosec // G304: a file this test just wrote
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestConvertEveryContractFormat(t *testing.T) {
	for ext, args := range map[string][]string{
		"wav":  nil,
		"mp3":  nil,
		"ogg":  {"-c:a", "libvorbis"},
		"flac": nil,
		"m4a":  {"-c:a", "aac"}, // ffmpeg writes the index at the end: not readable from a pipe
		"webm": {"-c:a", "libopus"},
	} {
		t.Run(ext, func(t *testing.T) {
			pcm, err := Convert(context.Background(), clip(t, ext, args...))
			if err != nil {
				t.Fatal(err)
			}
			// Lossy codecs pad a little; 6 s ± 0.1 s of 24 kHz mono 16-bit.
			if got := float64(len(pcm)) / float64(VoiceFormat.BytesPerSecond()); got < 5.9 || got > 6.1 {
				t.Errorf("duration = %.2f s, want 6", got)
			}
		})
	}
}

func TestConvertRejectsNonAudio(t *testing.T) {
	_, err := Convert(context.Background(), []byte("this is not audio"))
	if !errors.Is(err, ErrUnreadable) {
		t.Fatalf("err = %v, want ErrUnreadable", err)
	}
}
