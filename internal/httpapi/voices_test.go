package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"testing"
)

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
