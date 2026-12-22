package httpapi

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// T26: saved personalities – create, list, edit, choose, delete (the active one falls back to butler).
func TestPersonalities(t *testing.T) {
	a := newTestAPI(t)
	c := a.loggedIn()

	r := a.do(c, "GET", "/personalities", "")
	if expect(t, r, http.StatusOK, ""); r.list == nil || len(r.list) != 0 {
		t.Fatalf("empty list = %v", r.list)
	}
	r = a.do(c, "POST", "/personalities", `{"name": " Pirate ", "text": " A cheerful pirate. "}`)
	expect(t, r, http.StatusCreated, "")
	pirate := r.body["id"].(string)
	if !strings.HasPrefix(pirate, "pers_") || r.body["name"] != "Pirate" || r.body["text"] != "A cheerful pirate." {
		t.Fatalf("created = %v", r.body)
	}
	coach := a.do(c, "POST", "/personalities", `{"name": "Coach", "text": "Energetic."}`).body["id"].(string)
	if r := a.do(c, "GET", "/personalities", ""); len(r.list) != 2 || r.list[0].(map[string]any)["id"] != pirate {
		t.Fatalf("list = %v", r.list)
	}

	// Names are unique ignoring case, also when renaming.
	expect(t, a.do(c, "POST", "/personalities", `{"name": "pirate", "text": "x"}`), http.StatusConflict, "name_taken")
	expect(t, a.do(c, "PATCH", "/personalities/"+coach, `{"name": "PIRATE"}`), http.StatusConflict, "name_taken")

	r = a.do(c, "PATCH", "/personalities/"+pirate, `{"text": " A grumpy pirate. "}`)
	if expect(t, r, http.StatusOK, ""); r.body["text"] != "A grumpy pirate." || r.body["name"] != "Pirate" {
		t.Fatalf("updated = %v", r.body)
	}
	expect(t, a.do(c, "PATCH", "/personalities/pers_nope", `{"text": "x"}`), http.StatusNotFound, "not_found")

	// Choose it; another preset keeps the choice.
	r = a.do(c, "PATCH", "/settings", `{"personality": {"preset": "custom", "customId": "`+pirate+`"}}`)
	if expect(t, r, http.StatusOK, ""); fmt.Sprint(r.body["personality"]) != "map[customId:"+pirate+" preset:custom]" {
		t.Fatalf("chosen = %v", r.body["personality"])
	}
	r = a.do(c, "PATCH", "/settings", `{"personality": {"preset": "brief"}}`)
	if fmt.Sprint(r.body["personality"]) != "map[customId:"+pirate+" preset:brief]" {
		t.Fatalf("brief = %v", r.body["personality"])
	}
	expect(t, a.do(c, "PATCH", "/settings", `{"personality": {"preset": "custom"}}`), http.StatusOK, "")

	// Deleting the active one: Alfred is the butler again.
	expect(t, a.do(c, "DELETE", "/personalities/"+pirate, ""), http.StatusNoContent, "")
	if r := a.do(c, "GET", "/settings", ""); fmt.Sprint(r.body["personality"]) != "map[customId:<nil> preset:butler]" {
		t.Fatalf("after deleting the active one = %v", r.body["personality"])
	}
	expect(t, a.do(c, "DELETE", "/personalities/"+pirate, ""), http.StatusNotFound, "not_found")
	// Deleting one that is not active leaves the setting alone.
	expect(t, a.do(c, "PATCH", "/settings", `{"personality": {"preset": "friendly"}}`), http.StatusOK, "")
	expect(t, a.do(c, "DELETE", "/personalities/"+coach, ""), http.StatusNoContent, "")
	if r := a.do(c, "GET", "/settings", ""); fmt.Sprint(r.body["personality"]) != "map[customId:<nil> preset:friendly]" {
		t.Fatalf("after deleting another one = %v", r.body["personality"])
	}
}

func TestPersonalityValidation(t *testing.T) {
	a := newTestAPI(t)
	c := a.loggedIn()
	id := a.do(c, "POST", "/personalities", `{"name": "Pirate", "text": "Arr."}`).body["id"].(string)
	for _, tc := range []struct{ method, path, body, field string }{
		{"POST", "/personalities", `{"name": " ", "text": "x"}`, "name"},
		{"POST", "/personalities", `{"name": "` + strings.Repeat("ä", 41) + `", "text": "x"}`, "name"},
		{"POST", "/personalities", `{"name": "A", "text": "  "}`, "text"},
		{"POST", "/personalities", `{"name": "A", "text": "` + strings.Repeat("ä", 2001) + `"}`, "text"},
		{"POST", "/personalities", `{"text": "x"}`, "name"},
		{"PATCH", "/personalities/" + id, `{"text": ""}`, "text"},
		{"PATCH", "/personalities/" + id, `{"name": ""}`, "name"},
	} {
		fieldError(t, a.do(c, tc.method, tc.path, tc.body), tc.field)
	}
	expect(t, a.do(c, "PATCH", "/personalities/"+id, `{}`), http.StatusBadRequest, "invalid_input")
	expect(t, a.do(a.client(), "GET", "/personalities", ""), http.StatusUnauthorized, "unauthorized")
}
