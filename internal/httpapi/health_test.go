package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/platteXDlol/alfred-server/internal/contracttest"
)

func TestHealth(t *testing.T) {
	srv := contracttest.NewServer(t, NewHandler("1.2.3", nil, nil, nil, nil, nil, nil, nil, nil, nil, nil))

	res, err := srv.Client().Get(srv.URL + "/api/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()

	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.StatusCode)
	}
	if ct := res.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	var body map[string]string
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"status": "ok", "version": "1.2.3", "protocolVersion": ProtocolVersion}
	for k, v := range want {
		if body[k] != v {
			t.Errorf("%s = %q, want %q", k, body[k], v)
		}
	}
}

// POST /health is not in the contract, so this test bypasses contracttest.
func TestHealthRejectsOtherMethods(t *testing.T) {
	srv := httptest.NewServer(NewHandler("dev", nil, nil, nil, nil, nil, nil, nil, nil, nil, nil))
	defer srv.Close()

	res, err := http.Post(srv.URL+"/api/v1/health", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", res.StatusCode)
	}
}
