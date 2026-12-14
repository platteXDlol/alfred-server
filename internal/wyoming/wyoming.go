// Package wyoming reads and writes Wyoming events (PROTOCOL.md section 2):
// a JSON header line, optional extra JSON data and an optional binary payload.
package wyoming

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

var (
	// ErrMalformed means the bytes are not a valid Wyoming event.
	ErrMalformed = errors.New("malformed wyoming event")
	// ErrTooLarge means an event is bigger than the reader's limit.
	ErrTooLarge = errors.New("wyoming event too large")
)

// Event is one Wyoming event. Data is a JSON object or nil.
type Event struct {
	Type    string
	Data    json.RawMessage
	Payload []byte
}

// New returns an event of type typ with data marshalled to JSON (nil data = no data).
func New(typ string, data any) (Event, error) {
	ev := Event{Type: typ}
	if data != nil {
		b, err := json.Marshal(data)
		if err != nil {
			return Event{}, err
		}
		ev.Data = b
	}
	return ev, nil
}

// Decode unmarshals the event data into v.
func (e Event) Decode(v any) error {
	if e.Data == nil {
		return json.Unmarshal([]byte("{}"), v)
	}
	return json.Unmarshal(e.Data, v)
}

// Write sends e as one header line plus payload, in a single Write call.
func Write(w io.Writer, e Event) error {
	header, err := json.Marshal(struct {
		Type          string          `json:"type"`
		Data          json.RawMessage `json:"data,omitempty"`
		PayloadLength int             `json:"payload_length,omitempty"`
	}{e.Type, e.Data, len(e.Payload)})
	if err != nil {
		return err
	}
	frame := append(append(header, '\n'), e.Payload...)
	_, err = w.Write(frame)
	return err
}

// Reader reads events, refusing any event larger than its limit.
type Reader struct {
	br  *bufio.Reader
	max int
}

// NewReader returns a Reader for r; maxFrame bounds header, data and payload together.
func NewReader(r io.Reader, maxFrame int) *Reader {
	return &Reader{br: bufio.NewReader(r), max: maxFrame}
}

// Read returns the next event. At a clean end of stream it returns io.EOF; a stream
// that ends inside an event gives io.ErrUnexpectedEOF.
func (r *Reader) Read() (Event, error) {
	line, err := r.readLine()
	if err != nil {
		return Event{}, err
	}
	var h struct {
		Type          string          `json:"type"`
		Data          json.RawMessage `json:"data"`
		DataLength    int64           `json:"data_length"`
		PayloadLength int64           `json:"payload_length"`
	}
	if err := json.Unmarshal(line, &h); err != nil || h.Type == "" {
		return Event{}, fmt.Errorf("%w: header must be a JSON object with a type", ErrMalformed)
	}
	if !isObject(h.Data) && h.Data != nil && string(h.Data) != "null" {
		return Event{}, fmt.Errorf("%w: data must be an object", ErrMalformed)
	}
	if h.DataLength < 0 || h.PayloadLength < 0 {
		return Event{}, fmt.Errorf("%w: negative length", ErrMalformed)
	}
	if int64(len(line))+h.DataLength+h.PayloadLength > int64(r.max) {
		return Event{}, ErrTooLarge
	}
	ev := Event{Type: h.Type}
	if isObject(h.Data) {
		ev.Data = h.Data
	}
	if h.DataLength > 0 {
		extra := make([]byte, h.DataLength)
		if _, err := io.ReadFull(r.br, extra); err != nil {
			return Event{}, unexpected(err)
		}
		if ev.Data, err = merge(ev.Data, extra); err != nil {
			return Event{}, err
		}
	}
	if h.PayloadLength > 0 {
		ev.Payload = make([]byte, h.PayloadLength)
		if _, err := io.ReadFull(r.br, ev.Payload); err != nil {
			return Event{}, unexpected(err)
		}
	}
	return ev, nil
}

// readLine reads the header line in bufio-sized pieces, so a long line costs at most r.max.
func (r *Reader) readLine() ([]byte, error) {
	var line []byte
	for {
		chunk, err := r.br.ReadSlice('\n')
		if len(line)+len(chunk) > r.max {
			return nil, ErrTooLarge
		}
		line = append(line, chunk...)
		switch {
		case err == nil:
			return line, nil
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case errors.Is(err, io.EOF) && len(line) > 0:
			return nil, io.ErrUnexpectedEOF
		default:
			return nil, err
		}
	}
}

// merge puts the keys of extra (the data_length bytes) over inline data.
func merge(inline json.RawMessage, extra []byte) (json.RawMessage, error) {
	fields := map[string]json.RawMessage{}
	if inline != nil {
		if err := json.Unmarshal(inline, &fields); err != nil {
			return nil, fmt.Errorf("%w: data must be an object", ErrMalformed)
		}
	}
	var more map[string]json.RawMessage
	if !isObject(extra) || json.Unmarshal(extra, &more) != nil {
		return nil, fmt.Errorf("%w: extra data must be an object", ErrMalformed)
	}
	for k, v := range more {
		fields[k] = v
	}
	return json.Marshal(fields)
}

func isObject(b []byte) bool {
	b = bytes.TrimSpace(b)
	return len(b) > 0 && b[0] == '{'
}

func unexpected(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}
