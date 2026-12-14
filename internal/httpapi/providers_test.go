package httpapi

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const providerKey = "sk-provider-must-never-leak"

// loggedIn returns a client with a session after setup.
func (a *testAPI) loggedIn() *http.Client {
	c := a.client()
	a.setup(c)
	return c
}

// noKey fails if a response body contains the provider key.
func noKey(t *testing.T, r response) response {
	t.Helper()
	if strings.Contains(fmt.Sprint(r.body, r.list), providerKey) {
		t.Fatalf("response contains the API key: %v", r.body)
	}
	return r
}

// Acceptance (T5): given URL + key, when I test, then models are listed; no response ever contains the key.
func TestProviderCRUDAndTest(t *testing.T) {
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer "+providerKey {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"llama3"},{"id":"qwen3"}]}`))
	}))
	defer llm.Close()

	a := newTestAPI(t)
	c := a.loggedIn()

	r := noKey(t, a.do(c, "GET", "/providers", ""))
	expect(t, r, http.StatusOK, "")

	r = noKey(t, a.do(c, "POST", "/providers", `{"name":"Ollama","kind":"openai-compatible","baseUrl":"`+llm.URL+`/v1","apiKey":"`+providerKey+`"}`))
	expect(t, r, http.StatusCreated, "")
	id, _ := r.body["id"].(string)
	if r.body["hasApiKey"] != true || r.body["name"] != "Ollama" || !strings.HasPrefix(id, "prov_") {
		t.Fatalf("created = %v", r.body)
	}

	r = noKey(t, a.do(c, "POST", "/providers/"+id+"/test", ""))
	expect(t, r, http.StatusOK, "")
	if r.body["ok"] != true || fmt.Sprint(r.body["models"]) != "[llama3 qwen3]" {
		t.Fatalf("test result = %v", r.body)
	}

	// Rename only: the key stays.
	r = noKey(t, a.do(c, "PATCH", "/providers/"+id, `{"name":"Ollama GPU"}`))
	expect(t, r, http.StatusOK, "")
	if r.body["name"] != "Ollama GPU" || r.body["hasApiKey"] != true {
		t.Fatalf("patched = %v", r.body)
	}
	if r := a.do(c, "POST", "/providers/"+id+"/test", ""); r.body["ok"] != true {
		t.Fatalf("test after rename = %v", r.body)
	}

	r = noKey(t, a.do(c, "GET", "/providers", ""))
	if len(r.list) != 1 || !strings.Contains(fmt.Sprint(r.list), id) {
		t.Fatalf("list = %v", r.list)
	}

	// null removes the key; the provider then rejects the test.
	r = a.do(c, "PATCH", "/providers/"+id, `{"apiKey":null}`)
	expect(t, r, http.StatusOK, "")
	if r.body["hasApiKey"] != false {
		t.Fatalf("after key removal = %v", r.body)
	}
	if r := a.do(c, "POST", "/providers/"+id+"/test", ""); r.body["ok"] != false {
		t.Fatalf("test without key = %v", r.body)
	}

	expect(t, a.do(c, "DELETE", "/providers/"+id, ""), http.StatusNoContent, "")
	expect(t, a.do(c, "DELETE", "/providers/"+id, ""), http.StatusNotFound, "not_found")
}

func TestProviderNotFound(t *testing.T) {
	a := newTestAPI(t)
	c := a.loggedIn()
	expect(t, a.do(c, "PATCH", "/providers/prov_missing", `{"name":"X"}`), http.StatusNotFound, "not_found")
	expect(t, a.do(c, "POST", "/providers/prov_missing/test", ""), http.StatusNotFound, "not_found")
	expect(t, a.do(c, "DELETE", "/providers/prov_missing", ""), http.StatusNotFound, "not_found")
}

func TestProviderValidation(t *testing.T) {
	a := newTestAPI(t)
	c := a.loggedIn()
	fieldError(t, a.do(c, "POST", "/providers", `{"name":"","kind":"openai-compatible","baseUrl":"http://x"}`), "name")
	fieldError(t, a.do(c, "POST", "/providers", `{"name":"`+strings.Repeat("n", 81)+`","kind":"openai-compatible","baseUrl":"http://x"}`), "name")
	fieldError(t, a.do(c, "POST", "/providers", `{"name":"X","kind":"gemini","baseUrl":"http://x"}`), "kind")
	fieldError(t, a.do(c, "POST", "/providers", `{"name":"X","kind":"openai-compatible","baseUrl":"ollama:11434"}`), "baseUrl")
	fieldError(t, a.do(c, "POST", "/providers", `{"name":"X","kind":"openai-compatible","baseUrl":"http://u:p@x"}`), "baseUrl")

	r := a.do(c, "POST", "/providers", `{"name":"X","kind":"openai-compatible","baseUrl":"http://x"}`)
	expect(t, r, http.StatusCreated, "")
	id, _ := r.body["id"].(string)
	expect(t, a.do(c, "PATCH", "/providers/"+id, `{}`), http.StatusBadRequest, "invalid_input")
	fieldError(t, a.do(c, "PATCH", "/providers/"+id, `{"name":""}`), "name")
	fieldError(t, a.do(c, "PATCH", "/providers/"+id, `{"baseUrl":"ftp://x"}`), "baseUrl")
	fieldError(t, a.do(c, "PATCH", "/providers/"+id, `{"apiKey":42}`), "apiKey")
}

func TestProvidersNeedSession(t *testing.T) {
	a := newTestAPI(t)
	a.setup(a.client())
	expect(t, a.do(a.client(), "GET", "/providers", ""), http.StatusUnauthorized, "unauthorized")
}

func TestDeleteProviderInUse(t *testing.T) {
	a := newTestAPI(t)
	c := a.loggedIn()
	prov := a.addProvider(c, "Ollama (local)")
	ref := `{"providerId": "` + prov + `", "model": "m"}`
	expect(t, a.do(c, "PATCH", "/settings", `{"models": {"fastModel": `+ref+`, "speechToText": `+ref+`}}`), http.StatusOK, "")

	r := a.do(c, "DELETE", "/providers/"+prov, "")
	expect(t, r, http.StatusConflict, "provider_in_use")
	if want := "Ollama (local) is still used for speech to text and the fast model. Pick another model first."; r.body["message"] != want {
		t.Errorf("message = %q, want %q", r.body["message"], want)
	}

	expect(t, a.do(c, "PATCH", "/settings", `{"models": {"fastModel": null, "speechToText": null}}`), http.StatusOK, "")
	expect(t, a.do(c, "DELETE", "/providers/"+prov, ""), http.StatusNoContent, "")
}
