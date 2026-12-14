// Package audio handles raw PCM audio: its format and WAV files.
package audio

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
)

// Format describes signed little-endian PCM (Wyoming audio-start: rate, width, channels).
// The field types match the WAV header, so JSON from a device cannot overflow them.
type Format struct {
	Rate     uint32 `json:"rate"`
	Width    uint16 `json:"width"` // bytes per sample
	Channels uint16 `json:"channels"`
}

// BytesPerSecond is the data rate of f.
func (f Format) BytesPerSecond() int { return int(f.Rate) * int(f.Width) * int(f.Channels) }

var (
	// ErrNotPCM16 means the bytes are not a 16-bit PCM WAV file.
	ErrNotPCM16 = errors.New("not a 16-bit PCM WAV file")
	// ErrTooLong means the audio does not fit into a WAV file (4 GiB).
	ErrTooLong = errors.New("audio too long for a WAV file")
)

// EncodeWAV wraps pcm in a WAV header.
func EncodeWAV(pcm []byte, f Format) ([]byte, error) {
	if len(pcm) > math.MaxUint32-36 {
		return nil, ErrTooLong
	}
	size := uint32(len(pcm)) //nolint:gosec // G115: bounded by the check above
	var b bytes.Buffer
	b.Grow(44 + len(pcm))
	le := func(v any) { _ = binary.Write(&b, binary.LittleEndian, v) }
	b.WriteString("RIFF")
	le(36 + size)
	b.WriteString("WAVEfmt ")
	le(uint32(16))
	le(uint16(1)) // PCM
	le(f.Channels)
	le(f.Rate)
	le(f.Rate * uint32(f.Width) * uint32(f.Channels))
	le(f.Width * f.Channels)
	le(f.Width * 8)
	b.WriteString("data")
	le(size)
	b.Write(pcm)
	return b.Bytes(), nil
}

// DecodeWAV returns the samples and format of a 16-bit PCM WAV file. A data size
// larger than the file (streaming writers use 0xFFFFFFFF) means "until the end".
func DecodeWAV(b []byte) ([]byte, Format, error) {
	if len(b) < 12 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return nil, Format{}, ErrNotPCM16
	}
	var f Format
	for rest := b[12:]; len(rest) >= 8; {
		id, size := string(rest[:4]), int(binary.LittleEndian.Uint32(rest[4:8]))
		body := rest[8:]
		if id == "data" {
			if f.Rate == 0 {
				return nil, Format{}, ErrNotPCM16 // data before fmt
			}
			if size > len(body) || size < 0 {
				size = len(body)
			}
			if size%int(f.Width*f.Channels) != 0 {
				return nil, Format{}, ErrNotPCM16
			}
			return body[:size], f, nil
		}
		if size > len(body) {
			return nil, Format{}, ErrNotPCM16
		}
		if id == "fmt " {
			if size < 16 || binary.LittleEndian.Uint16(body[0:2]) != 1 || binary.LittleEndian.Uint16(body[14:16]) != 16 {
				return nil, Format{}, ErrNotPCM16
			}
			f = Format{Rate: binary.LittleEndian.Uint32(body[4:8]), Width: 2, Channels: binary.LittleEndian.Uint16(body[2:4])}
			if f.Rate <= 0 || f.Channels <= 0 {
				return nil, Format{}, ErrNotPCM16
			}
		}
		rest = body[size+size%2:] // chunks are padded to an even size
	}
	return nil, Format{}, ErrNotPCM16
}
