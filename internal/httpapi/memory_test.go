package httpapi

import (
	"net/http"
	"strings"
	"testing"
)

func TestMemoryFiles(t *testing.T) {
	a := newTestAPI(t)
	c := a.loggedIn()

	r := a.do(c, "GET", "/memory/user", "")
	expect(t, r, http.StatusOK, "")
	if r.body["file"] != "user" || r.body["content"] != "" || r.body["sizeBytes"] != 0.0 || r.body["limitBytes"] != 1375.0 {
		t.Fatalf("empty USER.md = %v", r.body)
	}

	r = a.do(c, "PUT", "/memory/memory", `{"content":"# Memory\n- Car service in January.\n"}`)
	expect(t, r, http.StatusOK, "")
	if r.body["file"] != "memory" || r.body["sizeBytes"] != 35.0 || r.body["limitBytes"] != 2200.0 {
		t.Fatalf("put = %v", r.body)
	}
	r = a.do(c, "GET", "/memory/memory", "")
	expect(t, r, http.StatusOK, "")
	if r.body["content"] != "# Memory\n- Car service in January.\n" {
		t.Fatalf("get after put = %v", r.body)
	}

	// The limit follows the setting.
	expect(t, a.do(c, "PATCH", "/settings", `{"memorySize":"medium"}`), http.StatusOK, "")
	if r = a.do(c, "GET", "/memory/user", ""); r.body["limitBytes"] != 2750.0 {
		t.Fatalf("medium limit = %v", r.body)
	}
}

func TestMemoryFileErrors(t *testing.T) {
	a := newTestAPI(t)
	c := a.loggedIn()

	r := a.do(c, "PUT", "/memory/user", `{"content":"`+strings.Repeat("a", 1376)+`"}`)
	expect(t, r, http.StatusRequestEntityTooLarge, "too_large")
	if !strings.Contains(r.body["message"].(string), "USER.md") {
		t.Errorf("message = %v", r.body["message"])
	}
	if r = a.do(c, "GET", "/memory/user", ""); r.body["content"] != "" {
		t.Fatalf("saved anyway: %v", r.body)
	}
	expect(t, a.do(c, "PUT", "/memory/user", `{}`), http.StatusBadRequest, "invalid_input")
	expect(t, a.do(c, "GET", "/memory/other", ""), http.StatusNotFound, "not_found")
	expect(t, a.do(a.client(), "GET", "/memory/user", ""), http.StatusUnauthorized, "")
}
