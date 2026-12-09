package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

const leakMarker = "sk-must-never-leak" // the API key in tests; must never show up in a result

// fake starts a provider double that answers routes (path+query → handler).
func fake(t *testing.T, routes map[string]http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h, ok := routes[r.URL.RequestURI()]
		if !ok {
			http.NotFound(w, r)
			return
		}
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func jsonBody(v any) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
}

func create(t *testing.T, s *Store, kind Kind, baseURL string, key *string) Provider {
	t.Helper()
	p, err := s.Create(context.Background(), Input{Name: "fake", Kind: kind, BaseURL: baseURL, APIKey: key})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func runTest(t *testing.T, s *Store, id string) TestResult {
	t.Helper()
	res, err := s.Test(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(fmt.Sprintf("%+v", res), leakMarker) {
		t.Fatalf("result contains the API key: %+v", res)
	}
	return res
}

func TestOpenAIModelsAndPerModelVoices(t *testing.T) {
	var gotAuth string
	srv := fake(t, map[string]http.HandlerFunc{
		"/v1/models": func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			jsonBody(map[string]any{"data": []map[string]any{{"id": "kokoro"}, {"id": "pocket-tts"}, {"id": "kokoro"}}})(w, r)
		},
		"/v1/audio/voices":                  jsonBody(map[string]any{"voices": []string{}}),
		"/v1/audio/voices?model=kokoro":     jsonBody(map[string]any{"voices": []any{"af_heart", map[string]any{"id": "am_adam", "name": "Adam"}}}),
		"/v1/audio/voices?model=pocket-tts": jsonBody(map[string]any{"voices": []string{"alba", "af_heart"}}),
	})
	s := newStore(t)
	for _, base := range []string{srv.URL, srv.URL + "/v1"} { // both URL forms work
		p := create(t, s, OpenAI, base, new(leakMarker))
		res := runTest(t, s, p.ID)
		if !res.OK {
			t.Fatalf("%s: not ok: %s", base, res.Message)
		}
		if gotAuth != "Bearer "+leakMarker {
			t.Errorf("Authorization = %q", gotAuth)
		}
		if !slices.Equal(res.Models, []string{"kokoro", "pocket-tts"}) {
			t.Errorf("models = %v", res.Models)
		}
		if !slices.Equal(res.Voices, []string{"af_heart", "am_adam", "alba"}) {
			t.Errorf("voices = %v", res.Voices)
		}
	}
}

func TestOpenAIWithoutVoicesEndpoint(t *testing.T) {
	var gotAuth = "unset"
	srv := fake(t, map[string]http.HandlerFunc{
		"/v1/models": func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			jsonBody(map[string]any{"data": []map[string]any{{"id": "llama3"}}})(w, r)
		},
	})
	s := newStore(t)
	res := runTest(t, s, create(t, s, OpenAI, srv.URL+"/v1", nil).ID)
	if !res.OK || !slices.Equal(res.Models, []string{"llama3"}) || res.Voices == nil || len(res.Voices) != 0 {
		t.Fatalf("result = %+v; want ok, [llama3], voices []", res)
	}
	if gotAuth != "" {
		t.Errorf("Authorization = %q, want none without a key", gotAuth)
	}
}

func TestAnthropicPagination(t *testing.T) {
	var headers http.Header
	srv := fake(t, map[string]http.HandlerFunc{
		"/v1/models?limit=100": func(w http.ResponseWriter, r *http.Request) {
			headers = r.Header
			jsonBody(map[string]any{"data": []map[string]any{{"id": "claude-a"}}, "has_more": true, "last_id": "claude-a"})(w, r)
		},
		"/v1/models?after_id=claude-a&limit=100": jsonBody(map[string]any{"data": []map[string]any{{"id": "claude-b"}}, "has_more": false}),
	})
	s := newStore(t)
	res := runTest(t, s, create(t, s, Anthropic, srv.URL, new(leakMarker)).ID)
	if !res.OK || !slices.Equal(res.Models, []string{"claude-a", "claude-b"}) || len(res.Voices) != 0 {
		t.Fatalf("result = %+v", res)
	}
	if headers.Get("X-Api-Key") != leakMarker || headers.Get("Anthropic-Version") != "2023-06-01" || headers.Get("Authorization") != "" {
		t.Errorf("headers = %v", headers)
	}
}

func TestFailuresAreOkFalse(t *testing.T) {
	slow := make(chan struct{})
	t.Cleanup(func() { close(slow) })
	cases := map[string]struct {
		handler http.HandlerFunc
		message string
	}{
		"bad key": {func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, `{"error":"invalid key `+leakMarker+`"}`, http.StatusUnauthorized)
		}, "API key"},
		"wrong url":    {http.NotFound, "base URL"},
		"server error": {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }, "HTTP 502"},
		"not json":     {func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>")) }, "model list"},
		"too big": {func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":[{"id":"` + strings.Repeat("a", 2<<20) + `"}]}`))
		}, "too large"},
		"too many models": {func(w http.ResponseWriter, r *http.Request) {
			rows := make([]map[string]string, maxModels+1)
			for i := range rows {
				rows[i] = map[string]string{"id": fmt.Sprint("m", i)}
			}
			jsonBody(map[string]any{"data": rows})(w, r)
		}, "too many"},
		"redirect": {func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://example.com/steal", http.StatusFound)
		}, "HTTP 302"},
		"timeout": {func(_ http.ResponseWriter, r *http.Request) {
			select {
			case <-slow:
			case <-r.Context().Done():
			}
		}, "No answer"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			srv := fake(t, map[string]http.HandlerFunc{"/v1/models": c.handler})
			s := newStore(t)
			s.timeout = 300 * time.Millisecond
			res := runTest(t, s, create(t, s, OpenAI, srv.URL, new(leakMarker)).ID)
			if res.OK || !strings.Contains(res.Message, c.message) {
				t.Fatalf("result = %+v; want ok=false and message containing %q", res, c.message)
			}
			if res.Models == nil || res.Voices == nil {
				t.Fatal("models and voices must be [] not null")
			}
		})
	}
}

func TestUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close() // nothing listens there now
	s := newStore(t)
	res := runTest(t, s, create(t, s, OpenAI, url, nil).ID)
	if res.OK || !strings.Contains(res.Message, "Cannot reach") {
		t.Fatalf("result = %+v", res)
	}
}

func TestTestUnknownProvider(t *testing.T) {
	if _, err := newStore(t).Test(context.Background(), "prov_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

// A lost or replaced secret.key must not end in a 500: the owner needs to enter the key again.
func TestUndecryptableKeyIsOkFalse(t *testing.T) {
	s := newStore(t)
	p := create(t, s, OpenAI, "http://127.0.0.1:1", new(leakMarker))
	if _, err := s.db.Exec("UPDATE provider SET api_key_enc = 'v1:00:00' WHERE id = ?", p.ID); err != nil {
		t.Fatal(err)
	}
	res := runTest(t, s, p.ID)
	if res.OK || !strings.Contains(res.Message, "enter the API key again") {
		t.Fatalf("result = %+v", res)
	}
}
