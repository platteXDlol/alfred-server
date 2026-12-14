package wyoming

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

const maxFrame = 1 << 10

func read(t *testing.T, stream string) (Event, error) {
	t.Helper()
	return NewReader(strings.NewReader(stream), maxFrame).Read()
}

func TestRoundTrip(t *testing.T) {
	ev, err := New("audio-chunk", map[string]int{"rate": 16000, "width": 2, "channels": 1})
	if err != nil {
		t.Fatal(err)
	}
	ev.Payload = []byte{1, 2, 3, 0, 255}
	var buf bytes.Buffer
	if err := Write(&buf, ev); err != nil {
		t.Fatal(err)
	}
	if err := Write(&buf, Event{Type: "audio-stop"}); err != nil {
		t.Fatal(err)
	}
	// One byte at a time: frames may arrive split across TCP reads.
	r := NewReader(iotest.OneByteReader(&buf), maxFrame)
	got, err := r.Read()
	if err != nil {
		t.Fatal(err)
	}
	if got.Type != "audio-chunk" || string(got.Data) != `{"channels":1,"rate":16000,"width":2}` || !bytes.Equal(got.Payload, ev.Payload) {
		t.Fatalf("got %s %s %v", got.Type, got.Data, got.Payload)
	}
	if got, err = r.Read(); err != nil || got.Type != "audio-stop" || got.Data != nil || got.Payload != nil {
		t.Fatalf("second event = %+v, %v", got, err)
	}
	if _, err := r.Read(); !errors.Is(err, io.EOF) {
		t.Fatalf("end of stream = %v, want io.EOF", err)
	}
}

// Upstream Wyoming sends data after the header line (data_length); it is merged over inline data.
func TestExternalDataIsMerged(t *testing.T) {
	stream := `{"type":"alfred-hello","data":{"protocol":"0.0.1","x":1},"data_length":20,"payload_length":2}` + "\n" +
		`{"protocol":"0.1.0"}` + "ab"
	ev, err := read(t, stream)
	if err != nil {
		t.Fatal(err)
	}
	var data struct {
		Protocol string `json:"protocol"`
		X        int    `json:"x"`
	}
	if err := ev.Decode(&data); err != nil || data.Protocol != "0.1.0" || data.X != 1 || string(ev.Payload) != "ab" {
		t.Fatalf("data = %+v (%v), payload %q", data, err, ev.Payload)
	}
}

func TestMalformed(t *testing.T) {
	for _, stream := range []string{
		"not json\n",
		"[1,2]\n",
		`{"data":{}}` + "\n",
		`{"type":""}` + "\n",
		`{"type":"x","data":[1]}` + "\n",
		`{"type":"x","data_length":3}` + "\n[1]",
		`{"type":"x","payload_length":-1}` + "\n",
		`{"type":"x","data_length":"5"}` + "\n",
	} {
		if _, err := read(t, stream); !errors.Is(err, ErrMalformed) {
			t.Errorf("%q: err = %v, want ErrMalformed", stream, err)
		}
	}
}

func TestTooLarge(t *testing.T) {
	for name, stream := range map[string]string{
		"header without newline": strings.Repeat("x", maxFrame+1),
		"declared payload":       `{"type":"audio-chunk","payload_length":2000}` + "\n",
		"declared data":          `{"type":"x","data_length":1000,"payload_length":100}` + "\n",
	} {
		if _, err := read(t, stream); !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: err = %v, want ErrTooLarge", name, err)
		}
	}
}

func TestTruncated(t *testing.T) {
	for _, stream := range []string{`{"type":"x"`, `{"type":"x","payload_length":5}` + "\nab"} {
		if _, err := read(t, stream); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("%q: err = %v, want io.ErrUnexpectedEOF", stream, err)
		}
	}
}
