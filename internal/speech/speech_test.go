package speech

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/platteXDlol/alfred-server/internal/audio"
	"github.com/platteXDlol/alfred-server/internal/provider"
)

var mic = audio.Format{Rate: 16000, Width: 2, Channels: 1}

func TestTranscribe(t *testing.T) {
	pcm := []byte{1, 2, 3, 4}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/transcriptions" || r.FormValue("model") != "whisper-small" {
			http.Error(w, "bad request "+r.URL.Path, http.StatusBadRequest)
			return
		}
		f, _, err := r.FormFile("file")
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		wav, _ := io.ReadAll(f)
		got, format, err := audio.DecodeWAV(wav)
		if err != nil || !bytes.Equal(got, pcm) || format != mic {
			http.Error(w, "bad wav", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"text": "  Turn on the lights. "})
	}))
	defer srv.Close()

	text, err := Transcribe(context.Background(), provider.NewConn(provider.OpenAI, srv.URL+"/v1", ""), "whisper-small", pcm, mic)
	if err != nil || text != "Turn on the lights." {
		t.Fatalf("Transcribe = %q, %v", text, err)
	}
}

func TestTranscribeErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "nope", http.StatusUnauthorized)
	}))
	defer srv.Close()
	ctx := context.Background()
	if _, err := Transcribe(ctx, provider.NewConn(provider.OpenAI, srv.URL, ""), "m", []byte{0, 0}, mic); err == nil {
		t.Fatal("want an error for HTTP 401")
	}
	if _, err := Transcribe(ctx, provider.NewConn(provider.Anthropic, srv.URL, ""), "m", []byte{0, 0}, mic); !errors.Is(err, ErrNoSpeechAPI) {
		t.Fatalf("anthropic: err = %v, want ErrNoSpeechAPI", err)
	}
}

func TestSynthesizeRawPCM(t *testing.T) {
	var req map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte{9, 8, 7, 6})
	}))
	defer srv.Close()

	format, pcm, err := Synthesize(context.Background(), provider.NewConn(provider.OpenAI, srv.URL, ""), "kokoro", "bm_george", nil, "Good evening.")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pcm.Close() }()
	got, _ := io.ReadAll(pcm)
	if format != (audio.Format{Rate: 24000, Width: 2, Channels: 1}) || !bytes.Equal(got, []byte{9, 8, 7, 6}) {
		t.Fatalf("format %+v, pcm %v", format, got)
	}
	if req["model"] != "kokoro" || req["input"] != "Good evening." || req["voice"] != "bm_george" || req["response_format"] != "pcm" {
		t.Fatalf("request = %v", req)
	}
}

// A custom voice: VoxCPM2 and CosyVoice clone it from a short recording and its words.
func TestSynthesizeWithCustomVoice(t *testing.T) {
	var req map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&req)
		_, _ = w.Write([]byte{0, 0})
	}))
	defer srv.Close()

	clone := &Clone{WAV: []byte("RIFF-wav"), Text: "Good evening, sir."}
	_, pcm, err := Synthesize(context.Background(), provider.NewConn(provider.OpenAI, srv.URL, ""), "voxcpm2", "", clone, "Hi.")
	if err != nil {
		t.Fatal(err)
	}
	_ = pcm.Close()
	// audio.cpp reads a plain string as a path on its own disk.
	if ref, _ := req["voice_ref"].(map[string]any); ref["type"] != "base64" || ref["data"] != base64.StdEncoding.EncodeToString(clone.WAV) || req["reference_text"] != clone.Text {
		t.Fatalf("request = %v", req)
	}
	// retry_badcase re-renders a whole sentence, which breaks streaming.
	if opts, _ := req["options"].(map[string]any); opts["retry_badcase"] != false {
		t.Errorf("options = %v", req["options"])
	}
	if _, hasVoice := req["voice"]; hasVoice {
		t.Errorf("a preset voice was sent with the clone: %v", req)
	}
}

// Newer audio.cpp versions send raw PCM and name its rate in a header (VoxCPM2: 48 kHz). Played at
// 24 kHz the voice was slow and deep.
func TestSynthesizePCMSampleRate(t *testing.T) {
	for header, want := range map[string]uint32{"48000": 48000, "": 24000, "fast": 24000, "0": 24000, "-1": 24000} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/octet-stream")
			if header != "" {
				w.Header().Set("X-Audio-Sample-Rate", header)
			}
			_, _ = w.Write([]byte{1, 0, 2, 0})
		}))
		format, pcm, err := Synthesize(context.Background(), provider.NewConn(provider.OpenAI, srv.URL, ""), "voxcpm2", "", nil, "Hi.")
		if err != nil {
			t.Fatal(err)
		}
		_ = pcm.Close()
		srv.Close()
		if format != (audio.Format{Rate: want, Width: 2, Channels: 1}) {
			t.Errorf("header %q: format %+v, want rate %d", header, format, want)
		}
	}
}

// audio.cpp answers with a WAV file whatever response_format says.
func TestSynthesizeWAV(t *testing.T) {
	var req map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "audio/wav")
		b, _ := audio.EncodeWAV([]byte{1, 0, 2, 0}, audio.Format{Rate: 22050, Width: 2, Channels: 1})
		_, _ = w.Write(b)
	}))
	defer srv.Close()

	format, pcm, err := Synthesize(context.Background(), provider.NewConn(provider.OpenAI, srv.URL, ""), "cosyvoice3", "", nil, "Hi.")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(pcm)
	if format.Rate != 22050 || !bytes.Equal(got, []byte{1, 0, 2, 0}) {
		t.Fatalf("format %+v, pcm %v", format, got)
	}
	if _, hasVoice := req["voice"]; hasVoice {
		t.Errorf("empty voice was sent: %v", req)
	}
}

func TestSynthesizeRejectsNonPCM(t *testing.T) {
	for _, ct := range []string{"application/json", "text/plain", "audio/mpeg", "audio/ogg"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", ct)
			_, _ = w.Write([]byte(`{"error":"model not loaded"}`))
		}))
		_, pcm, err := Synthesize(context.Background(), provider.NewConn(provider.OpenAI, srv.URL, ""), "m", "", nil, "Hi.")
		if pcm != nil {
			_ = pcm.Close()
		}
		srv.Close()
		if err == nil {
			t.Errorf("%s: want an error", ct)
		}
	}
}
