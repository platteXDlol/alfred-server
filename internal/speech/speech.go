// Package speech calls OpenAI-compatible speech APIs: speech to text
// (POST /v1/audio/transcriptions) and text to speech (POST /v1/audio/speech).
package speech

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"

	"github.com/platteXDlol/alfred-server/internal/audio"
	"github.com/platteXDlol/alfred-server/internal/provider"
)

// ErrNoSpeechAPI means the provider kind has no speech endpoints (Anthropic).
var ErrNoSpeechAPI = errors.New("this provider has no speech API; use an OpenAI-compatible provider")

const (
	maxTranscript = 64 << 10 // JSON answer of a transcription
	maxWAV        = 64 << 20 // a WAV answer is read whole before playing
)

// rawPCM is the format of response_format "pcm" in the OpenAI API (also Kokoro, Speaches).
var rawPCM = audio.Format{Rate: 24000, Width: 2, Channels: 1}

// Transcribe sends one recording as a WAV file and returns the recognised text.
func Transcribe(ctx context.Context, c provider.Conn, model string, pcm []byte, f audio.Format) (string, error) {
	if c.Kind != provider.OpenAI {
		return "", ErrNoSpeechAPI
	}
	wav, err := audio.EncodeWAV(pcm, f)
	if err != nil {
		return "", err
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("model", model)
	_ = mw.WriteField("response_format", "json")
	part, _ := mw.CreateFormFile("file", "speech.wav")
	_, _ = part.Write(wav)
	_ = mw.Close() // writes to a bytes.Buffer cannot fail

	res, err := c.Do(ctx, http.MethodPost, "/v1/audio/transcriptions", mw.FormDataContentType(), &body)
	if err != nil {
		return "", fmt.Errorf("speech to text: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	var out struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxTranscript)).Decode(&out); err != nil {
		return "", fmt.Errorf("speech to text: invalid answer: %w", err)
	}
	return strings.TrimSpace(out.Text), nil
}

// Synthesize asks for speech of text and returns its format and the PCM samples.
// Raw PCM is streamed as it arrives; a WAV answer is read whole and unpacked.
// The caller must close the returned reader.
func Synthesize(ctx context.Context, c provider.Conn, model, voice, text string) (audio.Format, io.ReadCloser, error) {
	if c.Kind != provider.OpenAI {
		return audio.Format{}, nil, ErrNoSpeechAPI
	}
	req := map[string]string{"model": model, "input": text, "response_format": "pcm"}
	if voice != "" {
		req["voice"] = voice
	}
	b, _ := json.Marshal(req) // a map of strings always marshals
	res, err := c.Do(ctx, http.MethodPost, "/v1/audio/speech", "application/json", bytes.NewReader(b))
	if err != nil {
		return audio.Format{}, nil, fmt.Errorf("text to speech: %w", err)
	}
	ct := res.Header.Get("Content-Type")
	switch {
	case strings.Contains(ct, "wav") || strings.Contains(ct, "wave"):
		defer func() { _ = res.Body.Close() }()
		wav, err := io.ReadAll(io.LimitReader(res.Body, maxWAV+1))
		if err != nil {
			return audio.Format{}, nil, fmt.Errorf("text to speech: %w", err)
		}
		if len(wav) > maxWAV {
			return audio.Format{}, nil, errors.New("text to speech: answer too large")
		}
		pcm, f, err := audio.DecodeWAV(wav)
		if err != nil {
			return audio.Format{}, nil, fmt.Errorf("text to speech: %w", err)
		}
		return f, io.NopCloser(bytes.NewReader(pcm)), nil
	case strings.Contains(ct, "json"), strings.HasPrefix(ct, "text/"), strings.Contains(ct, "mpeg"), strings.Contains(ct, "ogg"):
		_ = res.Body.Close()
		return audio.Format{}, nil, fmt.Errorf("text to speech: answer is %s, not audio", ct)
	default:
		return rawPCM, res.Body, nil
	}
}
