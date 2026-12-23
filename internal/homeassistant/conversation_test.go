package homeassistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// haReply builds a /api/conversation/process answer.
func haReply(responseType, speech, code string) string {
	r := map[string]any{"response": map[string]any{
		"response_type": responseType,
		"speech":        map[string]any{"plain": map[string]any{"speech": speech}},
		"data":          map[string]any{"code": code},
	}}
	b, _ := json.Marshal(r)
	return string(b)
}

func fakeConversation(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle("POST /api/conversation/process", h)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts
}

func TestConverseHandled(t *testing.T) {
	for _, responseType := range []string{"action_done", "query_answer"} {
		var got map[string]string
		var auth string
		ts := fakeConversation(t, func(w http.ResponseWriter, r *http.Request) {
			auth = r.Header.Get("Authorization")
			_ = json.NewDecoder(r.Body).Decode(&got)
			_, _ = w.Write([]byte(haReply(responseType, "Turned on the light", "")))
		})
		reply, err := Converse(context.Background(), ts.URL+"/", leakMarker, "de", "Turn on the kitchen light")
		if err != nil || reply != (Reply{Text: "Turned on the light", Handled: true, Answer: responseType == "query_answer"}) {
			t.Fatalf("%s: Converse = %+v, %v", responseType, reply, err)
		}
		// Only HA's built-in intents: HA must never hand the text to its own LLM.
		want := map[string]string{"text": "Turn on the kitchen light", "agent_id": "conversation.home_assistant", "language": "de"}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("request %s = %q, want %q (body %v)", k, got[k], v, got)
			}
		}
		if auth != "Bearer "+leakMarker {
			t.Errorf("Authorization = %q", auth)
		}
	}
}

// HA's error answers (no_intent_match, no_valid_targets, …) are not failures: the text goes on.
func TestConverseNotHandled(t *testing.T) {
	ts := fakeConversation(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(haReply("error", "Sorry, I couldn't understand that", "no_intent_match")))
	})
	reply, err := Converse(context.Background(), ts.URL, leakMarker, "en", "What is the meaning of life?")
	if err != nil || reply != (Reply{}) {
		t.Fatalf("Converse = %+v, %v; want not handled", reply, err)
	}
}

func TestConverseFailures(t *testing.T) {
	var release chan struct{} // per subtest; closed before its server closes
	cases := map[string]struct {
		h       http.HandlerFunc
		message string
	}{
		"bad token": {func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "echo "+leakMarker, http.StatusUnauthorized)
		}, "access token"},
		"server error": {func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}, "HTTP 500"},
		"not json": {func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>")) }, "not a valid answer"},
		"redirect": {func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://example.com/steal", http.StatusTemporaryRedirect)
		}, "HTTP 307"},
		"hangs": {func(_ http.ResponseWriter, r *http.Request) {
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}, "did not answer in time"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			release = make(chan struct{})
			ts := fakeConversation(t, c.h)
			t.Cleanup(func() { close(release) }) // runs before ts.Close (LIFO)
			const limit = 200 * time.Millisecond
			ctx, cancel := context.WithTimeout(context.Background(), limit)
			defer cancel()
			start := time.Now()
			reply, err := Converse(ctx, ts.URL, leakMarker, "en", "Turn on the light")
			if took := time.Since(start); took > limit+500*time.Millisecond {
				t.Errorf("took %s", took)
			}
			if err == nil || reply.Handled || !strings.Contains(err.Error(), c.message) || strings.Contains(err.Error(), leakMarker) {
				t.Fatalf("handled %v, err %v; want an error containing %q", reply.Handled, err, c.message)
			}
		})
	}
}

func TestConverseNotConfigured(t *testing.T) {
	if _, err := Converse(context.Background(), "", "", "en", "hi"); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("err = %v", err)
	}
}
