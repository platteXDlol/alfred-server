package webui

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// site writes a small SvelteKit build (adapter-static with fallback index.html).
func site(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range map[string]string{
		"index.html":                 "<!doctype html>app",
		"robots.txt":                 "User-agent: *",
		"_app/immutable/entry/a1.js": "console.log(1)",
		"api":                        "a file named api must not shadow the API",
	} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func get(t *testing.T, h http.Handler, method, path string) (status int, cache, body string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec.Code, rec.Header().Get("Cache-Control"), rec.Body.String()
}

var api = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "api") })

func TestServesTheAppAndKeepsTheAPI(t *testing.T) {
	h := Handler(api, site(t))
	for _, tc := range []struct {
		method, path, body, cache string
		status                    int
	}{
		{"GET", "/api/v1/health", "api", "", 200},
		{"POST", "/api/v1/auth/login", "api", "", 200},
		{"GET", "/api", "api", "", 200},
		{"GET", "/", "<!doctype html>app", "no-cache", 200},
		{"GET", "/settings", "<!doctype html>app", "no-cache", 200}, // a client-side route
		{"GET", "/devices/", "<!doctype html>app", "no-cache", 200},
		{"GET", "/_app/", "<!doctype html>app", "no-cache", 200}, // no directory listing
		{"GET", "/index.html", "<!doctype html>app", "no-cache", 200},
		{"GET", "/robots.txt", "User-agent: *", "", 200},
		{"GET", "/_app/immutable/entry/a1.js", "console.log(1)", "public, max-age=31536000, immutable", 200},
		{"HEAD", "/", "", "no-cache", 200},
		{"GET", "/_app/immutable/entry/gone.js", "", "", 404},               // a missing asset is not the app
		{"GET", "/../../etc/passwd", "<!doctype html>app", "no-cache", 200}, // cleaned, never the real file
		{"POST", "/settings", "", "", 405},
	} {
		status, cache, body := get(t, h, tc.method, tc.path)
		if status != tc.status || (tc.body != "" && body != tc.body) || cache != tc.cache {
			t.Errorf("%s %s = %d %q cache %q; want %d %q cache %q", tc.method, tc.path, status, body, cache, tc.status, tc.body, tc.cache)
		}
	}
}

func TestWithoutAWebDirOnlyTheAPIAnswers(t *testing.T) {
	h := Handler(api, "")
	if _, _, body := get(t, h, "GET", "/api/v1/health"); body != "api" {
		t.Errorf("api = %q", body)
	}
}
