package search

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const leakMarker = "search-key-must-never-leak"

// fake serves one provider's answer and records the request.
func fake(t *testing.T, status int, body string) (*httptest.Server, *http.Request, *map[string]any) {
	t.Helper()
	var got http.Request
	reqBody := map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = *r.Clone(context.Background())
		_ = json.NewDecoder(r.Body).Decode(&reqBody)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &got, &reqBody
}

func TestProviders(t *testing.T) {
	results := func(field string) string {
		var items []string
		for i := range 7 { // more than the 5 Alfred keeps
			items = append(items, `{"title":"T`+string(rune('0'+i))+`","url":"https://e.org/`+string(rune('0'+i))+`","`+field+`":"S`+string(rune('0'+i))+`"}`)
		}
		return "[" + strings.Join(items, ",") + "]"
	}
	for _, c := range []struct {
		kind, body string
		check      func(t *testing.T, r *http.Request, body map[string]any)
	}{
		{"searxng", `{"results":` + results("content") + `}`, func(t *testing.T, r *http.Request, _ map[string]any) {
			if r.Method != "GET" || r.URL.Path != "/search" || r.URL.Query().Get("q") != "weather in Bern" || r.URL.Query().Get("format") != "json" {
				t.Errorf("request %s %s", r.Method, r.URL)
			}
		}},
		{"brave", `{"web":{"results":` + results("description") + `}}`, func(t *testing.T, r *http.Request, _ map[string]any) {
			if r.Method != "GET" || r.URL.Path != "/res/v1/web/search" || r.URL.Query().Get("q") != "weather in Bern" ||
				r.URL.Query().Get("count") != "5" || r.Header.Get("X-Subscription-Token") != leakMarker {
				t.Errorf("request %s %s, token %q", r.Method, r.URL, r.Header.Get("X-Subscription-Token"))
			}
		}},
		{"tavily", `{"results":` + results("content") + `}`, func(t *testing.T, r *http.Request, body map[string]any) {
			if r.Method != "POST" || r.URL.Path != "/search" || body["query"] != "weather in Bern" || body["max_results"] != float64(5) ||
				r.Header.Get("Authorization") != "Bearer "+leakMarker {
				t.Errorf("request %s %s, body %v, auth %q", r.Method, r.URL, body, r.Header.Get("Authorization"))
			}
		}},
	} {
		t.Run(c.kind, func(t *testing.T) {
			srv, req, body := fake(t, http.StatusOK, c.body)
			got, err := Search(context.Background(), c.kind, srv.URL, leakMarker, "weather in Bern")
			if err != nil {
				t.Fatal(err)
			}
			c.check(t, req, *body)
			if len(got) != 5 || got[0] != (Result{Title: "T0", URL: "https://e.org/0", Snippet: "S0"}) {
				t.Fatalf("results = %+v", got)
			}
		})
	}
}

func TestFailuresHaveOwnerMessages(t *testing.T) {
	stolen := false
	thief := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { stolen = true }))
	t.Cleanup(thief.Close)
	for _, c := range []struct {
		name, kind string
		status     int
		body, want string
	}{
		{"searxng json off", "searxng", 403, "Forbidden", "JSON output is disabled"},
		{"brave bad key", "brave", 401, `{"error":"` + leakMarker + `"}`, "rejected the API key"},
		{"tavily bad key", "tavily", 401, "", "rejected the API key"},
		{"rate limit", "brave", 429, "", "too many requests"},
		{"server error", "tavily", 500, "", "HTTP 500"},
		{"not json", "searxng", 200, "<html>", "not a valid search answer"},
		{"redirect", "brave", 302, "", "HTTP 302"},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if c.status == 302 {
					http.Redirect(w, r, thief.URL, http.StatusFound)
					return
				}
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(c.body))
			}))
			defer srv.Close()
			_, err := Search(context.Background(), c.kind, srv.URL, leakMarker, "q")
			if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), leakMarker) {
				t.Fatalf("err = %v, want %q without the key", err, c.want)
			}
		})
	}
	if stolen {
		t.Fatal("followed a redirect with the key")
	}

	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	if _, err := Search(context.Background(), "searxng", down.URL, "", "q"); err == nil || !strings.Contains(err.Error(), "Cannot reach SearXNG") {
		t.Fatalf("unreachable: %v", err)
	}

	release := make(chan struct{})
	hang := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(hang.Close)
	t.Cleanup(func() { close(release) }) // before hang.Close (LIFO)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := Search(ctx, "tavily", hang.URL, "k", "q"); err == nil || !strings.Contains(err.Error(), "did not answer in time") {
		t.Fatalf("hang: %v", err)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("hang took %s", took)
	}
}

func TestNotConfigured(t *testing.T) {
	for _, c := range [][3]string{{"", "", ""}, {"searxng", "", ""}, {"brave", "", ""}, {"tavily", "", ""}, {"bing", "http://x", "k"}} {
		if _, err := Search(context.Background(), c[0], c[1], c[2], "q"); err == nil {
			t.Errorf("%v: no error", c)
		}
	}
}

func TestTest(t *testing.T) {
	srv, _, _ := fake(t, http.StatusOK, `{"results":[{"title":"a","url":"u","content":"c"}]}`)
	if msg, err := Test(context.Background(), "searxng", srv.URL, ""); err != nil || msg != "SearXNG works: 1 result." {
		t.Fatalf("Test = %q, %v", msg, err)
	}
	// SearXNG answers 200 with no results when all its engines are blocked.
	srv, _, _ = fake(t, http.StatusOK, `{"results":[]}`)
	if _, err := Test(context.Background(), "searxng", srv.URL, ""); err == nil || !strings.Contains(err.Error(), "found nothing") {
		t.Fatalf("no results: %v", err)
	}
	if TurnTimeout != 5*time.Second || TestTimeout != 10*time.Second {
		t.Fatalf("limits %s %s", TurnTimeout, TestTimeout)
	}
}
