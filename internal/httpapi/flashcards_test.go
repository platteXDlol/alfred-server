package httpapi

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestDecksAPI(t *testing.T) {
	a := newTestAPI(t)
	c := a.loggedIn()
	if r := a.do(c, "GET", "/decks", ""); r.list == nil || len(r.list) != 0 {
		t.Fatalf("empty list = %v", r.list)
	}
	r := a.do(c, "POST", "/decks", `{"name": " Spanish "}`)
	expect(t, r, http.StatusCreated, "")
	deck := r.body["id"].(string)
	if r.body["name"] != "Spanish" || r.body["cardCount"] != 0.0 || r.body["newCount"] != 0.0 {
		t.Fatalf("created = %v", r.body)
	}
	expect(t, a.do(c, "POST", "/decks", `{"name": "spanish"}`), http.StatusConflict, "name_taken")
	fieldError(t, a.do(c, "POST", "/decks", `{"name": " "}`), "name")
	fieldError(t, a.do(c, "POST", "/decks", `{"name": "`+strings.Repeat("ä", 81)+`"}`), "name")
	r = a.do(c, "PATCH", "/decks/"+deck, `{"name": "Spanish A1"}`)
	if expect(t, r, http.StatusOK, ""); r.body["name"] != "Spanish A1" {
		t.Fatalf("renamed = %v", r.body)
	}
	expect(t, a.do(c, "PATCH", "/decks/deck_nope", `{"name": "x"}`), http.StatusNotFound, "not_found")
	expect(t, a.do(c, "DELETE", "/decks/"+deck, ""), http.StatusNoContent, "")
	expect(t, a.do(c, "DELETE", "/decks/"+deck, ""), http.StatusNotFound, "not_found")
	expect(t, a.do(a.client(), "GET", "/decks", ""), http.StatusUnauthorized, "unauthorized")
}

func TestCardsAPI(t *testing.T) {
	a := newTestAPI(t)
	c := a.loggedIn()
	deck := a.do(c, "POST", "/decks", `{"name": "Spanish"}`).body["id"].(string)
	cards := "/decks/" + deck + "/cards"
	r := a.do(c, "POST", cards, `{"front": " Fisch ", "back": " fish "}`)
	expect(t, r, http.StatusCreated, "")
	card := r.body["id"].(string)
	if fmt.Sprint(r.body) != "map[back:fish due:<nil> front:Fisch id:"+card+" intervalDays:0 repetitions:0]" {
		t.Fatalf("created = %v", r.body)
	}
	fieldError(t, a.do(c, "POST", cards, `{"front": "x"}`), "back")
	fieldError(t, a.do(c, "POST", cards, `{"front": "`+strings.Repeat("ä", 501)+`", "back": "x"}`), "front")
	expect(t, a.do(c, "POST", "/decks/deck_nope/cards", `{"front": "a", "back": "b"}`), http.StatusNotFound, "not_found")
	r = a.do(c, "PATCH", cards+"/"+card, `{"back": "the fish"}`)
	if expect(t, r, http.StatusOK, ""); r.body["back"] != "the fish" || r.body["front"] != "Fisch" {
		t.Fatalf("updated = %v", r.body)
	}
	expect(t, a.do(c, "PATCH", cards+"/"+card, `{}`), http.StatusBadRequest, "invalid_input")
	fieldError(t, a.do(c, "PATCH", cards+"/"+card, `{"front": " "}`), "front")
	if r := a.do(c, "GET", cards, ""); len(r.list) != 1 {
		t.Fatalf("cards = %v", r.list)
	}
	if r := a.do(c, "GET", "/decks", ""); r.list[0].(map[string]any)["cardCount"] != 1.0 || r.list[0].(map[string]any)["newCount"] != 1.0 {
		t.Fatalf("deck counts = %v", r.list)
	}
	expect(t, a.do(c, "DELETE", cards+"/"+card, ""), http.StatusNoContent, "")
	expect(t, a.do(c, "DELETE", cards+"/"+card, ""), http.StatusNotFound, "not_found")
}

func TestImportAPI(t *testing.T) {
	a := newTestAPI(t)
	c := a.loggedIn()
	deck := a.do(c, "POST", "/decks", `{"name": "Spanish"}`).body["id"].(string)
	imp := func(body string) response {
		return a.do(c, "POST", "/decks/"+deck+"/import", body, "Content-Type", "text/csv")
	}

	r := imp("Fisch\tfish\nHund\tdog\n")
	if expect(t, r, http.StatusOK, ""); r.body["added"] != 2.0 || r.body["skipped"] != 0.0 {
		t.Fatalf("import = %v", r.body)
	}
	if r := imp("Fisch\tfish\nKatze\tcat\n"); r.body["added"] != 1.0 || r.body["skipped"] != 1.0 {
		t.Fatalf("second import = %v", r.body)
	}
	r = imp("Maus\tmouse\nVogel\n")
	expect(t, r, http.StatusBadRequest, "invalid_csv")
	if msg := fmt.Sprint(r.body["fields"].(map[string]any)["csv"]); msg != "Line 2: no back side." {
		t.Fatalf("fields.csv = %q", msg)
	}
	if r := a.do(c, "GET", "/decks/"+deck+"/cards", ""); len(r.list) != 3 {
		t.Fatalf("a refused import stored cards: %d", len(r.list))
	}
	expect(t, imp(strings.Repeat("a\tb\n", 300000)), http.StatusRequestEntityTooLarge, "too_large")
	expect(t, a.do(c, "POST", "/decks/deck_nope/import", "a\tb", "Content-Type", "text/csv"), http.StatusNotFound, "not_found")
}
