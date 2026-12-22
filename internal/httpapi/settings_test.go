package httpapi

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// leakCanary is sent as the Home Assistant token; no response may ever contain it.
const leakCanary = "ha-token-must-never-leak"

// addProvider creates a provider through the API and returns its id.
func (a *testAPI) addProvider(c *http.Client, name string) string {
	a.t.Helper()
	r := a.do(c, "POST", "/providers", `{"name":"`+name+`","kind":"openai-compatible","baseUrl":"http://ollama:11434/v1"}`)
	expect(a.t, r, http.StatusCreated, "")
	return r.body["id"].(string)
}

func TestSettingsDefaultsAndUpdate(t *testing.T) {
	a := newTestAPI(t)
	c := a.loggedIn()

	r := a.do(c, "GET", "/settings", "")
	expect(t, r, http.StatusOK, "")
	if want := "map[assistantName:Alfred formOfAddress: homeAssistant:map[hasToken:false url:<nil>] language:<nil> memorySize:small models:map[fastModel:<nil> fastModelAnswers:false fullModel:<nil> speechToText:<nil> textToSpeech:<nil>] personality:map[customText: preset:butler] search:map[hasApiKey:false kind:<nil> url:<nil>] sessionIdleMinutes:15 weatherLocation:<nil>]"; fmt.Sprint(r.body) != want {
		t.Fatalf("defaults = %v", r.body)
	}

	prov := a.addProvider(c, "Ollama")
	r = a.do(c, "PATCH", "/settings", `{
		"assistantName": " Jarvis ",
		"formOfAddress": " Master ",
		"language": "de",
		"memorySize": "medium",
		"sessionIdleMinutes": 30,
		"personality": {"preset": "custom", "customText": " A cheerful pirate. "},
		"models": {
			"fastModel": {"providerId": "`+prov+`", "model": " llama3.2:3b ", "contextTokens": 4096},
			"fastModelAnswers": true,
			"textToSpeech": {"providerId": "`+prov+`", "model": "kokoro", "voice": "bm_george"}
		},
		"homeAssistant": {"url": "http://homeassistant.local:8123", "token": "`+leakCanary+`"},
		"search": {"kind": "searxng", "url": "http://searxng:8080"}
	}`)
	expect(t, r, http.StatusOK, "")
	if strings.Contains(fmt.Sprint(r.body), leakCanary) {
		t.Fatalf("response contains the token: %v", r.body)
	}
	if r.body["assistantName"] != "Jarvis" || r.body["formOfAddress"] != "Master" || r.body["language"] != "de" || r.body["memorySize"] != "medium" || r.body["sessionIdleMinutes"] != 30.0 {
		t.Errorf("names = %v", r.body)
	}
	models := r.body["models"].(map[string]any)
	if fmt.Sprint(models["fastModel"]) != "map[contextTokens:4096 model:llama3.2:3b providerId:"+prov+"]" ||
		fmt.Sprint(models["textToSpeech"]) != "map[model:kokoro providerId:"+prov+" voice:bm_george]" {
		t.Errorf("models = %v", models)
	}
	if models["fastModelAnswers"] != true {
		t.Errorf("fastModelAnswers = %v", models["fastModelAnswers"])
	}
	if fmt.Sprint(r.body["homeAssistant"]) != "map[hasToken:true url:http://homeassistant.local:8123]" {
		t.Errorf("homeAssistant = %v", r.body["homeAssistant"])
	}
	if fmt.Sprint(r.body["personality"]) != "map[customText:A cheerful pirate. preset:custom]" {
		t.Errorf("personality = %v", r.body["personality"])
	}
	// Another preset keeps the own text; custom cannot lose its text.
	r = a.do(c, "PATCH", "/settings", `{"personality": {"preset": "brief"}}`)
	if expect(t, r, http.StatusOK, ""); fmt.Sprint(r.body["personality"]) != "map[customText:A cheerful pirate. preset:brief]" {
		t.Errorf("personality after brief = %v", r.body["personality"])
	}
	fieldError(t, a.do(c, "PATCH", "/settings", `{"personality": {"preset": "custom", "customText": ""}}`), "personality.customText")
	r = a.do(c, "PATCH", "/settings", `{"personality": {"preset": "custom"}}`)
	expect(t, r, http.StatusOK, "")
	fieldError(t, a.do(c, "PATCH", "/settings", `{"personality": {"customText": " "}}`), "personality.customText")

	// Only the fields sent change; null clears a model, a URL and a secret.
	r = a.do(c, "PATCH", "/settings", `{"models": {"fastModel": null}, "homeAssistant": {"token": null}, "search": {"url": null}, "language": null}`)
	expect(t, r, http.StatusOK, "")
	models = r.body["models"].(map[string]any)
	if r.body["language"] != nil {
		t.Errorf("language not cleared: %v", r.body["language"])
	}
	if models["fastModel"] != nil || models["textToSpeech"] == nil || models["fastModelAnswers"] != true || r.body["assistantName"] != "Jarvis" {
		t.Errorf("after partial update = %v", r.body)
	}
	if fmt.Sprint(r.body["homeAssistant"]) != "map[hasToken:false url:http://homeassistant.local:8123]" ||
		fmt.Sprint(r.body["search"]) != "map[hasApiKey:false kind:searxng url:<nil>]" {
		t.Errorf("services = %v %v", r.body["homeAssistant"], r.body["search"])
	}
	if got := a.do(c, "GET", "/settings", ""); fmt.Sprint(got.body) != fmt.Sprint(r.body) {
		t.Errorf("GET after PATCH = %v, want %v", got.body, r.body)
	}
}

// Field error keys are dotted for nested fields, like the dashboard expects (W7).
func TestSettingsValidation(t *testing.T) {
	a := newTestAPI(t)
	c := a.loggedIn()
	prov := a.addProvider(c, "Ollama")

	for _, tc := range []struct{ body, field string }{
		{`{"assistantName": "  "}`, "assistantName"},
		{`{"assistantName": "` + strings.Repeat("a", 41) + `"}`, "assistantName"},
		{`{"formOfAddress": "` + strings.Repeat("ä", 41) + `"}`, "formOfAddress"},
		{`{"homeAssistant": {"url": "homeassistant.local"}}`, "homeAssistant.url"},
		{`{"homeAssistant": {"url": "http://192.168.1.29/api/mcp"}}`, "homeAssistant.url"},
		{`{"homeAssistant": {"url": "http://192.168.1.29/api/mcp/assist/"}}`, "homeAssistant.url"},
		{`{"homeAssistant": {"url": "http://192.168.1.29/api"}}`, "homeAssistant.url"},
		{`{"homeAssistant": {"token": 42}}`, "homeAssistant.token"},
		{`{"search": {"url": "ftp://searxng"}}`, "search.url"},
		{`{"search": {"kind": "bing"}}`, "search.kind"},
		{`{"language": "German"}`, "language"},
		{`{"language": "DE"}`, "language"},
		{`{"language": 42}`, "language"},
		{`{"memorySize": "huge"}`, "memorySize"},
		{`{"memorySize": null}`, "memorySize"},
		{`{"sessionIdleMinutes": 0}`, "sessionIdleMinutes"},
		{`{"sessionIdleMinutes": 121}`, "sessionIdleMinutes"},
		{`{"sessionIdleMinutes": 1.5}`, "sessionIdleMinutes"},
		{`{"sessionIdleMinutes": null}`, "sessionIdleMinutes"},
		{`{"personality": null}`, "personality"},
		{`{"personality": {}}`, "personality"},
		{`{"personality": {"preset": "pirate"}}`, "personality.preset"},
		{`{"personality": {"preset": "custom"}}`, "personality.customText"}, // no stored text yet
		{`{"personality": {"preset": "custom", "customText": "  "}}`, "personality.customText"},
		{`{"personality": {"preset": "custom", "customText": "` + strings.Repeat("ä", 2001) + `"}}`, "personality.customText"},
		{`{"personality": {"customText": 42}}`, "personality.customText"},
		{`{"models": {"fullModel": {"providerId": "` + prov + `", "model": "x", "contextTokens": 511}}}`, "models.fullModel"},
		{`{"models": {"fullModel": {"providerId": "` + prov + `", "model": "x", "contextTokens": 2000001}}}`, "models.fullModel"},
		{`{"models": {"speechToText": {"providerId": "` + prov + `", "model": "x", "contextTokens": 4096}}}`, "models.speechToText"},
		{`{"models": {"fastModel": {"providerId": "prov_nope", "model": "x"}}}`, "models.fastModel"},
		{`{"models": {"fullModel": {"providerId": "` + prov + `", "model": " "}}}`, "models.fullModel"},
		{`{"models": {"fastModel": {"providerId": "` + prov + `", "model": "x", "voice": "v"}}}`, "models.fastModel"},
		{`{"models": {"speechToText": "whisper"}}`, "models.speechToText"},
		{`{"models": {"fastModelAnswers": "yes"}}`, "models.fastModelAnswers"},
		{`{"models": {"fastModelAnswers": null}}`, "models.fastModelAnswers"},
	} {
		fieldError(t, a.do(c, "PATCH", "/settings", tc.body), tc.field)
	}

	// Alfred adds /api/mcp itself; the owner learns that at the field, not later from a 404.
	r := a.do(c, "PATCH", "/settings", `{"homeAssistant": {"url": "http://192.168.1.29/api/mcp"}}`)
	if msg := r.body["fields"].(map[string]any)["homeAssistant.url"]; !strings.Contains(fmt.Sprint(msg), "without /api") {
		t.Errorf("homeAssistant.url message = %v", msg)
	}
	// A reverse-proxy sub path is fine.
	expect(t, a.do(c, "PATCH", "/settings", `{"homeAssistant": {"url": "https://proxy.lab/home-assistant/"}}`), http.StatusOK, "")

	// Several problems are reported at once, and nothing is saved.
	r = a.do(c, "PATCH", "/settings", `{"assistantName": "Jarvis", "models": {"speechToText": {"providerId": "prov_nope", "model": "x"}}, "search": {"kind": "bing"}}`)
	fieldError(t, r, "models.speechToText")
	fieldError(t, r, "search.kind")
	if got := a.do(c, "GET", "/settings", ""); got.body["assistantName"] != "Alfred" {
		t.Errorf("a rejected PATCH changed the name: %v", got.body)
	}

	expect(t, a.do(c, "PATCH", "/settings", `{}`), http.StatusBadRequest, "invalid_input")
	expect(t, a.do(c, "PATCH", "/settings", `[]`), http.StatusBadRequest, "invalid_input")
}

func TestSettingsNeedLogin(t *testing.T) {
	a := newTestAPI(t)
	c := a.client()
	expect(t, a.do(c, "GET", "/settings", ""), http.StatusUnauthorized, "unauthorized")
	expect(t, a.do(c, "PATCH", "/settings", `{"formOfAddress": "Sir"}`), http.StatusUnauthorized, "unauthorized")
}
