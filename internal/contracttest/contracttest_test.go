package contracttest

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// recorder is a testing.TB that collects errors instead of failing,
// so these tests can check that the helper reports contract violations.
type recorder struct {
	testing.TB
	mu   sync.Mutex
	errs []string
}

func (r *recorder) Errorf(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.errs = append(r.errs, fmt.Sprintf(format, args...))
}

func (r *recorder) messages() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.errs, "\n")
}

func jsonHandler(status int, body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	})
}

func TestServer(t *testing.T) {
	cases := []struct {
		name    string
		handler http.Handler
		method  string
		path    string
		wantErr string // empty: response must pass
	}{
		{"valid response", jsonHandler(200, `{"status":"ok","version":"1.0.0","protocolVersion":"0.1.0"}`),
			"GET", "/api/v1/health", ""},
		{"field not in contract", jsonHandler(200, `{"status":"ok","version":"1.0.0","protocolVersion":"0.1.0","uptime":5}`),
			"GET", "/api/v1/health", "uptime"},
		{"missing required field", jsonHandler(200, `{"status":"ok","version":"1.0.0"}`),
			"GET", "/api/v1/health", "protocolVersion"},
		{"wrong value", jsonHandler(200, `{"status":"broken","version":"1.0.0","protocolVersion":"0.1.0"}`),
			"GET", "/api/v1/health", "status"},
		{"undocumented status", jsonHandler(418, `{"status":"ok","version":"1.0.0","protocolVersion":"0.1.0"}`),
			"GET", "/api/v1/health", "418"},
		{"endpoint not in contract", jsonHandler(200, `{}`),
			"GET", "/api/v1/nope", "not in the contract"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := &recorder{TB: t}
			srv := NewServer(rec, tc.handler)

			req, err := http.NewRequest(tc.method, srv.URL+tc.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			res, err := srv.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = res.Body.Close()

			got := rec.messages()
			switch {
			case tc.wantErr == "" && got != "":
				t.Errorf("unexpected contract error:\n%s", got)
			case tc.wantErr != "" && !strings.Contains(got, tc.wantErr):
				t.Errorf("want a contract error mentioning %q, got:\n%s", tc.wantErr, got)
			}
		})
	}
}
