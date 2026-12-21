package audio

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
)

// VoiceFormat is how custom voices are stored and sent: 24 kHz mono 16-bit PCM.
var VoiceFormat = Format{Rate: 24000, Width: 2, Channels: 1}

// MaxConvertSeconds caps the decoded length; longer uploads come back cut to it.
const MaxConvertSeconds = "300"

// ErrUnreadable means ffmpeg could not decode the upload as audio.
var ErrUnreadable = errors.New("not a readable audio file")

// Convert decodes an uploaded recording (WAV, MP3, OGG, FLAC, M4A, WebM, …) with ffmpeg
// and returns it as VoiceFormat PCM.
func Convert(ctx context.Context, src []byte) ([]byte, error) {
	// A file, not stdin: M4A often has its index at the end, which a pipe cannot seek to.
	f, err := os.CreateTemp("", "alfred-upload-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(src)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, err
	}
	var out, stderr bytes.Buffer
	// -t: a small, highly compressed file could decode to hours of audio; MaxConvertSeconds bounds memory.
	//nolint:gosec // G204: fixed program and flags; the only variable is our own temp file
	cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-v", "error", "-i", f.Name(), "-t", MaxConvertSeconds,
		"-vn", "-ac", "1", "-ar", "24000", "-f", "s16le", "-acodec", "pcm_s16le", "pipe:1")
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		if _, failed := errors.AsType[*exec.ExitError](err); failed {
			return nil, fmt.Errorf("%w: %s", ErrUnreadable, bytes.TrimSpace(stderr.Bytes()))
		}
		return nil, err // ffmpeg missing or ctx ended: a server problem, not the upload's
	}
	if out.Len() == 0 {
		return nil, ErrUnreadable // e.g. a video without sound
	}
	return out.Bytes(), nil
}
