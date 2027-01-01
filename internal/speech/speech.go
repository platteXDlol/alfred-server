// Package speech calls OpenAI-compatible speech APIs: speech to text
// (POST /v1/audio/transcriptions) and text to speech (POST /v1/audio/speech).
package speech

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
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
		return "", err
	}
	defer func() { _ = res.Body.Close() }()
	var out struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxTranscript)).Decode(&out); err != nil {
		return "", fmt.Errorf("invalid answer: %w", err)
	}
	return strings.TrimSpace(out.Text), nil
}

// Clone is a custom voice: a recording (WAV) and the words spoken in it.
type Clone struct {
	WAV  []byte
	Text string
}

// Synthesize asks for speech of text and returns its format and the PCM samples.
// With clone, the voice is cloned from its recording (VoxCPM2, CosyVoice) instead of a preset voice.
// Raw PCM is streamed as it arrives; a WAV answer is read whole and unpacked.
// The caller must close the returned reader.
func Synthesize(ctx context.Context, c provider.Conn, model, voice string, clone *Clone, text string) (audio.Format, io.ReadCloser, error) {
	if c.Kind != provider.OpenAI {
		return audio.Format{}, nil, ErrNoSpeechAPI
	}
	req := map[string]any{"model": model, "input": text, "response_format": "pcm"}
	switch {
	case clone != nil:
		req["voice_ref"] = map[string]string{"type": "base64", "data": base64.StdEncoding.EncodeToString(clone.WAV)}
		if clone.Text != "" {
			req["reference_text"] = clone.Text
		}
		// retry_badcase re-renders a whole sentence when it sounds off, which breaks streaming.
		req["options"] = map[string]bool{"retry_badcase": false}
	case voice != "":
		req["voice"] = voice
	}
	b, _ := json.Marshal(req) // strings, bools and maps of them always marshal
	res, err := c.Do(ctx, http.MethodPost, "/v1/audio/speech", "application/json", bytes.NewReader(b))
	if err != nil {
		return audio.Format{}, nil, err
	}
	ct := res.Header.Get("Content-Type")
	switch {
	case strings.Contains(ct, "wav") || strings.Contains(ct, "wave"):
		defer func() { _ = res.Body.Close() }()
		wav, err := io.ReadAll(io.LimitReader(res.Body, maxWAV+1))
		if err != nil {
			return audio.Format{}, nil, err
		}
		if len(wav) > maxWAV {
			return audio.Format{}, nil, errors.New("answer too large")
		}
		pcm, f, err := audio.DecodeWAV(wav)
		if err != nil {
			return audio.Format{}, nil, err
		}
		return f, io.NopCloser(bytes.NewReader(pcm)), nil
	case strings.Contains(ct, "json"), strings.HasPrefix(ct, "text/"), strings.Contains(ct, "mpeg"), strings.Contains(ct, "ogg"):
		_ = res.Body.Close()
		return audio.Format{}, nil, fmt.Errorf("answer is %s, not audio", ct)
	default:
		f := rawPCM
		if rate, err := strconv.ParseUint(res.Header.Get("X-Audio-Sample-Rate"), 10, 32); err == nil && rate > 0 { // audio.cpp
			f.Rate = uint32(rate)
		}
		return f, res.Body, nil
	}
}
