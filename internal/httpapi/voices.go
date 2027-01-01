package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/platteXDlol/alfred-server/internal/audio"
	"github.com/platteXDlol/alfred-server/internal/speech"
	"github.com/platteXDlol/alfred-server/internal/voices"
)

const (
	maxVoiceUpload   = 100 << 20 // contract: at most 100 MB
	minVoiceMs       = 5000
	maxVoiceName     = 80
	maxReferenceText = 1000
	transcribeLimit  = time.Minute
)

func (a *server) listVoices(w http.ResponseWriter, r *http.Request) {
	list, err := a.voices.List(r.Context())
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// checkVoiceFields validates name and reference text; nil means "not sent".
func checkVoiceFields(fields map[string]string, name, referenceText *string) {
	if name != nil && (*name == "" || utf8.RuneCountInString(*name) > maxVoiceName) {
		fields["name"] = "Must be 1 to 80 characters."
	}
	if referenceText != nil && utf8.RuneCountInString(*referenceText) > maxReferenceText {
		fields["referenceText"] = "Must be at most 1000 characters."
	}
}

func (a *server) uploadVoice(w http.ResponseWriter, r *http.Request) {
	// Room for the form fields and multipart framing around the file; above 10 MB it waits on disk.
	r.Body = http.MaxBytesReader(w, r.Body, maxVoiceUpload+64<<10)
	if err := r.ParseMultipartForm(10 << 20); err != nil { //nolint:gosec // G120: bounded by MaxBytesReader above
		if _, tooBig := errors.AsType[*http.MaxBytesError](err); tooBig {
			writeTooLarge(w, r.ContentLength)
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_input", "Send the voice as multipart/form-data.")
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	name := strings.TrimSpace(r.FormValue("name"))
	referenceText := strings.TrimSpace(r.FormValue("referenceText"))
	fields := map[string]string{}
	checkVoiceFields(fields, &name, &referenceText)

	var clip []byte
	file, header, err := r.FormFile("audio")
	switch {
	case err != nil:
		fields["audio"] = "Choose a recording."
	case header.Size > maxVoiceUpload:
		_ = file.Close()
		writeTooLarge(w, header.Size)
		return
	default:
		clip, err = io.ReadAll(file)
		_ = file.Close()
		if err != nil {
			writeInternal(w, r, err)
			return
		}
	}
	if len(fields) > 0 {
		writeFieldErrors(w, fields)
		return
	}

	pcm, err := audio.Convert(r.Context(), clip)
	if errors.Is(err, audio.ErrUnreadable) {
		writeFieldErrors(w, map[string]string{"audio": "Cannot read this file. Use WAV, MP3, OGG, FLAC, M4A or WebM."})
		return
	}
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	if ms := len(pcm) * 1000 / audio.VoiceFormat.BytesPerSecond(); ms < minVoiceMs {
		writeFieldErrors(w, map[string]string{"audio": fmt.Sprintf("Must be at least 5 seconds long; this clip is %.1f s.", float64(ms)/1000)})
		return
	}
	if len(pcm) > audio.MaxVoiceBytes {
		pcm = pcm[:audio.MaxVoiceBytes]
		referenceText = "" // the words of the whole recording do not fit its first seconds
	}
	if referenceText == "" {
		referenceText = a.transcribe(r.Context(), pcm)
	}
	v, err := a.voices.Create(r.Context(), name, referenceText, pcm)
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, v)
}

func writeTooLarge(w http.ResponseWriter, size int64) {
	msg := "The file is larger than 100 MB."
	if size > maxVoiceUpload {
		msg = fmt.Sprintf("The file is %.1f MB; the limit is 100 MB.", float64(size)/(1<<20))
	}
	writeError(w, http.StatusRequestEntityTooLarge, "too_large", msg)
}

// transcribe fills a missing reference text with the configured speech to text;
// without one, or when it fails, the text stays empty and the owner can add it later.
func (a *server) transcribe(ctx context.Context, pcm []byte) string {
	s, err := a.settings.Get(ctx)
	if err != nil || s.Models.SpeechToText == nil {
		return ""
	}
	ref := s.Models.SpeechToText
	conn, err := a.providers.Conn(ctx, ref.ProviderID)
	if err != nil {
		slog.Warn("voice upload: no speech to text for the reference text", "err", err)
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, transcribeLimit)
	defer cancel()
	text, err := speech.Transcribe(ctx, conn, ref.Model, pcm, audio.VoiceFormat)
	if err != nil {
		slog.Warn("voice upload: transcribing the reference text failed", "err", err)
		return ""
	}
	return text
}

func (a *server) updateVoice(w http.ResponseWriter, r *http.Request) {
	var p struct {
		Name          *string `json:"name"`
		ReferenceText *string `json:"referenceText"`
	}
	if !decodeJSON(w, r, &p) {
		return
	}
	if p.Name == nil && p.ReferenceText == nil {
		writeError(w, http.StatusBadRequest, "invalid_input", "Send at least one field to change.")
		return
	}
	for _, f := range []*string{p.Name, p.ReferenceText} {
		if f != nil {
			*f = strings.TrimSpace(*f)
		}
	}
	fields := map[string]string{}
	checkVoiceFields(fields, p.Name, p.ReferenceText)
	if len(fields) > 0 {
		writeFieldErrors(w, fields)
		return
	}
	v, err := a.voices.Update(r.Context(), r.PathValue("id"), p.Name, p.ReferenceText)
	if errors.Is(err, voices.ErrNotFound) {
		writeNotFound(w)
		return
	}
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (a *server) deleteVoice(w http.ResponseWriter, r *http.Request) {
	err := a.voices.Delete(r.Context(), r.PathValue("id"))
	if errors.Is(err, voices.ErrNotFound) {
		writeNotFound(w)
		return
	}
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *server) voiceAudio(w http.ResponseWriter, r *http.Request) {
	pcm, err := a.voices.Audio(r.Context(), r.PathValue("id"))
	if errors.Is(err, voices.ErrNotFound) {
		writeNotFound(w)
		return
	}
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	wav, err := audio.EncodeWAV(pcm, audio.VoiceFormat)
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("X-Content-Type-Options", "nosniff") // never rendered as anything but audio
	_, _ = w.Write(wav)                                 //nolint:gosec // G705: server-made WAV with a fixed type, not HTML
}
