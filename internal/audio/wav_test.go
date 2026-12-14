package audio

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
)

func TestWAVRoundTrip(t *testing.T) {
	pcm := []byte{1, 0, 255, 127, 0, 128}
	f := Format{Rate: 16000, Width: 2, Channels: 1}
	b, err := EncodeWAV(pcm, f)
	if err != nil {
		t.Fatal(err)
	}
	got, gotF, err := DecodeWAV(b)
	if err != nil || !bytes.Equal(got, pcm) || gotF != f {
		t.Fatalf("DecodeWAV = %v %+v %v", got, gotF, err)
	}
}

// wav builds a file by hand: extra chunks before data, and a data size that may lie.
func wav(rate uint32, audioFormat, bits uint16, dataSize uint32, data []byte) []byte {
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(0xFFFFFFFF))
	b.WriteString("WAVEfmt ")
	for _, v := range []any{uint32(16), audioFormat, uint16(1), rate, rate * 2, uint16(2), bits} {
		if err := binary.Write(&b, binary.LittleEndian, v); err != nil {
			panic(err)
		}
	}
	b.WriteString("LIST")
	_ = binary.Write(&b, binary.LittleEndian, uint32(3))
	b.WriteString("abc\x00") // odd chunk size: one pad byte
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, dataSize)
	b.Write(data)
	return b.Bytes()
}

func TestDecodeWAVSkipsChunksAndStreamingSize(t *testing.T) {
	// Streaming servers (audio.cpp) write 0xFFFFFFFF as data size: take what is there.
	pcm, f, err := DecodeWAV(wav(24000, 1, 16, 0xFFFFFFFF, []byte{1, 2, 3, 4}))
	if err != nil || !bytes.Equal(pcm, []byte{1, 2, 3, 4}) || f != (Format{Rate: 24000, Width: 2, Channels: 1}) {
		t.Fatalf("DecodeWAV = %v %+v %v", pcm, f, err)
	}
}

func TestDecodeWAVRejects(t *testing.T) {
	for name, b := range map[string][]byte{
		"not RIFF":   []byte("hello world, not a wave file at all"),
		"float":      wav(24000, 3, 32, 4, []byte{1, 2, 3, 4}),
		"8 bit":      wav(24000, 1, 8, 4, []byte{1, 2, 3, 4}),
		"no data":    wav(16000, 1, 16, 0, nil)[:48],
		"truncated":  []byte("RIFF\x00\x00"),
		"odd length": wav(24000, 1, 16, 3, []byte{1, 2, 3}),
	} {
		if _, _, err := DecodeWAV(b); !errors.Is(err, ErrNotPCM16) {
			t.Errorf("%s: err = %v, want ErrNotPCM16", name, err)
		}
	}
}
