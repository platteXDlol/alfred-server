package httpapi

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/platteXDlol/alfred-server/internal/audio"
)

// wavClip is a recording of the given length at 16 kHz, so the upload has to be converted.
func wavClip(t *testing.T, seconds float64) []byte {
	t.Helper()
	f := audio.Format{Rate: 16000, Width: 2, Channels: 1}
	pcm := make([]byte, int(seconds*float64(f.BytesPerSecond()))&^1)
	for i := 0; i < len(pcm); i += 2 {
		pcm[i] = byte(i) // not silence
	}
	b, err := audio.EncodeWAV(pcm, f)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// upload posts a voice as multipart/form-data; fields are name/value pairs.
func (a *testAPI) upload(c *http.Client, clip []byte, fields ...string) response {
	a.t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for i := 0; i+1 < len(fields); i += 2 {
		_ = mw.WriteField(fields[i], fields[i+1])
	}
	if clip != nil {
		part, _ := mw.CreateFormFile("audio", "clip.wav")
		_, _ = part.Write(clip)
	}
	_ = mw.Close()
	return a.do(c, "POST", "/voices", body.String(), "Content-Type", mw.FormDataContentType())
}

func TestSettingsCustomVoice(t *testing.T) {
	a := newTestAPI(t)
	c := a.loggedIn()
	prov := a.addProvider(c, "Speaches")
	v, err := a.voices.Create(context.Background(), "Butler", "Good evening, sir.", make([]byte, 6*48000))
	if err != nil {
		t.Fatal(err)
	}
	model := func(role, extra string) string {
		return `{"models": {"` + role + `": {"providerId": "` + prov + `", "model": "m"` + extra + `}}}`
	}

	for _, tc := range []struct{ body, field string }{
		{model("textToSpeech", `, "customVoiceId": "voice_nope"`), "models.textToSpeech"},
		{model("textToSpeech", `, "voice": "bm_george", "customVoiceId": "`+v.ID+`"`), "models.textToSpeech"},
		{model("fastModel", `, "customVoiceId": "`+v.ID+`"`), "models.fastModel"},
	} {
		fieldError(t, a.do(c, "PATCH", "/settings", tc.body), tc.field)
	}

	r := a.do(c, "PATCH", "/settings", model("textToSpeech", `, "customVoiceId": "`+v.ID+`"`))
	expect(t, r, http.StatusOK, "")
	if got := fmt.Sprint(r.body["models"].(map[string]any)["textToSpeech"]); got != "map[customVoiceId:"+v.ID+" model:m providerId:"+prov+"]" {
		t.Fatalf("textToSpeech = %s", got)
	}

	// Deleting the voice falls back to the provider's default voice; the choice stays.
	if err := a.voices.Delete(context.Background(), v.ID); err != nil {
		t.Fatal(err)
	}
	r = a.do(c, "GET", "/settings", "")
	if got := fmt.Sprint(r.body["models"].(map[string]any)["textToSpeech"]); got != "map[model:m providerId:"+prov+"]" {
		t.Errorf("after deleting the voice: textToSpeech = %s", got)
	}
}

func TestVoicesUploadListPlayEditDelete(t *testing.T) {
	a := newTestAPI(t)
	c := a.loggedIn()

	r := a.upload(c, wavClip(t, 12.4), "name", " Butler ", "referenceText", "Good evening, sir.")
	expect(t, r, http.StatusCreated, "")
	id := r.body["id"].(string)
	if r.body["name"] != "Butler" || r.body["referenceText"] != "Good evening, sir." || r.body["durationMs"] != 12400.0 {
		t.Fatalf("uploaded = %v", r.body)
	}
	if r := a.do(c, "GET", "/voices", ""); len(r.list) != 1 || r.list[0].(map[string]any)["id"] != id {
		t.Fatalf("list = %v", r.list)
	}

	// Playback is the stored, converted recording: 24 kHz mono WAV of the same length.
	res, err := c.Get(a.srv.URL + "/api/v1/voices/" + id + "/audio")
	if err != nil {
		t.Fatal(err)
	}
	wav, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	pcm, f, err := audio.DecodeWAV(wav)
	if err != nil || res.Header.Get("Content-Type") != "audio/wav" || f != audio.VoiceFormat {
		t.Fatalf("audio: %s, %+v, %v", res.Header.Get("Content-Type"), f, err)
	}
	if ms := len(pcm) * 1000 / f.BytesPerSecond(); ms < 12300 || ms > 12500 {
		t.Errorf("stored length = %d ms", ms)
	}

	r = a.do(c, "PATCH", "/voices/"+id, `{"name": "Butler (evening)"}`)
	expect(t, r, http.StatusOK, "")
	if r.body["name"] != "Butler (evening)" || r.body["referenceText"] != "Good evening, sir." {
		t.Errorf("renamed = %v", r.body)
	}
	r = a.do(c, "PATCH", "/voices/"+id, `{"referenceText": ""}`)
	if expect(t, r, http.StatusOK, ""); r.body["referenceText"] != "" {
		t.Errorf("cleared text = %v", r.body)
	}
	fieldError(t, a.do(c, "PATCH", "/voices/"+id, `{"name": " "}`), "name")
	fieldError(t, a.do(c, "PATCH", "/voices/"+id, `{"referenceText": "`+strings.Repeat("a", 1001)+`"}`), "referenceText")

	expect(t, a.do(c, "DELETE", "/voices/"+id, ""), http.StatusNoContent, "")
	expect(t, a.do(c, "DELETE", "/voices/"+id, ""), http.StatusNotFound, "not_found")
	expect(t, a.do(c, "PATCH", "/voices/"+id, `{"name": "x"}`), http.StatusNotFound, "not_found")
	expect(t, a.do(c, "GET", "/voices/"+id+"/audio", ""), http.StatusNotFound, "not_found")
}

func TestVoiceUploadIsCheckedAndStoresNothingOnError(t *testing.T) {
	a := newTestAPI(t)
	c := a.loggedIn()
	clip := wavClip(t, 6)

	for _, tc := range []struct {
		clip   []byte
		fields []string
		field  string
	}{
		{wavClip(t, 3), []string{"name", "Short"}, "audio"},
		{[]byte("not audio at all"), []string{"name", "Text"}, "audio"},
		{nil, []string{"name", "No clip"}, "audio"},
		{clip, nil, "name"},
		{clip, []string{"name", strings.Repeat("a", 81)}, "name"},
		{clip, []string{"name", "Butler", "referenceText", strings.Repeat("a", 1001)}, "referenceText"},
	} {
		fieldError(t, a.upload(c, tc.clip, tc.fields...), tc.field)
	}
	r := a.upload(c, wavClip(t, 3), "name", "Short")
	if msg := fmt.Sprint(r.body["fields"].(map[string]any)["audio"]); msg != "Must be at least 5 seconds long; this clip is 3.0 s." {
		t.Errorf("message = %q", msg)
	}

	expect(t, a.upload(c, make([]byte, 100<<20+1), "name", "Huge"), http.StatusRequestEntityTooLarge, "too_large")
	if r := a.do(c, "GET", "/voices", ""); len(r.list) != 0 {
		t.Errorf("stored after errors: %v", r.list)
	}
}

func TestVoiceUploadTranscribesAMissingReferenceText(t *testing.T) {
	a := newTestAPI(t)
	c := a.loggedIn()

	// Without speech to text the text stays empty and the upload still works.
	r := a.upload(c, wavClip(t, 6), "name", "Butler")
	if expect(t, r, http.StatusCreated, ""); r.body["referenceText"] != "" {
		t.Errorf("referenceText = %v", r.body["referenceText"])
	}

	stt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/transcriptions" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"text": " Good evening, sir. "}`))
	}))
	t.Cleanup(stt.Close)
	r = a.do(c, "POST", "/providers", `{"name":"Speaches","kind":"openai-compatible","baseUrl":"`+stt.URL+`/v1"}`)
	expect(t, r, http.StatusCreated, "")
	expect(t, a.do(c, "PATCH", "/settings", `{"models": {"speechToText": {"providerId": "`+r.body["id"].(string)+`", "model": "whisper"}}}`), http.StatusOK, "")

	r = a.upload(c, wavClip(t, 6), "name", "Grandma")
	if expect(t, r, http.StatusCreated, ""); r.body["referenceText"] != "Good evening, sir." {
		t.Errorf("transcribed referenceText = %q", r.body["referenceText"])
	}
}

// Any length may be uploaded; the first 14 s are kept, and only their words as reference text.
func TestLongVoiceUploadIsCut(t *testing.T) {
	a := newTestAPI(t)
	c := a.loggedIn()
	r := a.upload(c, wavClip(t, 40), "name", "No speech to text", "referenceText", "All the words of 40 seconds")
	if expect(t, r, http.StatusCreated, ""); r.body["durationMs"] != 14000.0 || r.body["referenceText"] != "" {
		t.Errorf("voice = %v; want 14 s and no text that does not fit", r.body)
	}

	heard := 0
	stt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f, _, err := r.FormFile("file")
		if err != nil {
			t.Error(err)
			return
		}
		b, _ := io.ReadAll(f)
		heard = len(b)
		_, _ = w.Write([]byte(`{"text": "The first words"}`))
	}))
	t.Cleanup(stt.Close)
	r = a.do(c, "POST", "/providers", `{"name":"Speaches","kind":"openai-compatible","baseUrl":"`+stt.URL+`/v1"}`)
	expect(t, r, http.StatusCreated, "")
	expect(t, a.do(c, "PATCH", "/settings", `{"models": {"speechToText": {"providerId": "`+r.body["id"].(string)+`", "model": "whisper"}}}`), http.StatusOK, "")
	r = a.upload(c, wavClip(t, 40), "name", "Long", "referenceText", "All the words of 40 seconds")
	if expect(t, r, http.StatusCreated, ""); r.body["referenceText"] != "The first words" || heard > 14*48000+100 {
		t.Errorf("voice = %v, %d bytes transcribed", r.body, heard)
	}

	// Exactly 14 s is not cut, so the owner's text stays.
	r = a.upload(c, wavClip(t, 14), "name", "Fits", "referenceText", "My words")
	if expect(t, r, http.StatusCreated, ""); r.body["referenceText"] != "My words" || r.body["durationMs"] != 14000.0 {
		t.Errorf("voice = %v", r.body)
	}
}

func TestVoicesNeedLogin(t *testing.T) {
	a := newTestAPI(t)
	c := a.client()
	for _, r := range []response{
		a.do(c, "GET", "/voices", ""),
		a.upload(c, wavClip(t, 6), "name", "Butler"),
		a.do(c, "PATCH", "/voices/voice_x", `{"name": "x"}`),
		a.do(c, "DELETE", "/voices/voice_x", ""),
		a.do(c, "GET", "/voices/voice_x/audio", ""),
	} {
		expect(t, r, http.StatusUnauthorized, "unauthorized")
	}
}
