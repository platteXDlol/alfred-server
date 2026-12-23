package configured

import (
	"slices"
	"testing"

	"github.com/platteXDlol/alfred-server/internal/turn"
)

func TestSeveralListItems(t *testing.T) {
	for text, want := range map[string]bool{
		"Can you add eggs and butter to the shopping list?": true,
		"Put milk, bread on my list":                        true,
		"Setz Eier und Butter auf die Einkaufsliste.":       true,
		"Add salt & pepper to the to-do list":               true,
		"Put milk on the shopping list":                     false,
		"Alfred, put milk on the shopping list, please.":    true, // a comma is not worth a mistake: the full model can do it too
		"Turn on the kitchen and the bedroom light":         false,
		"Listen and relax":                                  false,
	} {
		if got := severalListItems(text); got != want {
			t.Errorf("severalListItems(%q) = %v, want %v", text, got, want)
		}
	}
}

// T42: Home Assistant's own command adds "eggs and butter" as one item. The full model gets the
// sentence instead and adds each item with its list tool.
func TestSeveralListItemsAreSeparate(t *testing.T) {
	w := newWorld(t, haDone) // HA would handle anything
	addTodoTools(w, "todo__", "Shopping list")
	w.heard, w.llmTodo = "Add eggs and butter to the shopping list", `{"action":"add","items":["eggs","butter"]}`
	m, err := w.load(t, complete(), w.srv.URL+"/ha")
	if err != nil {
		t.Fatal(err)
	}
	s, _, err := runTurn(t, m)
	if err != nil || s.path != turn.PathFullModel || w.haTexts != nil {
		t.Fatalf("path %s, HA heard %q, err %v", s.path, w.haTexts, err)
	}
	want := []string{`todo__HassListAddItem {"item":"eggs","name":"Shopping list"}`, `todo__HassListAddItem {"item":"butter","name":"Shopping list"}`}
	if !slices.Equal(w.haCalls, want) {
		t.Errorf("HA calls = %q, want %q", w.haCalls, want)
	}
	// Without a full model HA's one item is better than nothing.
	w = newWorld(t, haDone)
	w.heard = "Add eggs and butter to the shopping list"
	c := complete()
	c.Models.FullModel = nil
	if m, err = w.load(t, c, w.srv.URL+"/ha"); err != nil {
		t.Fatal(err)
	}
	if s, _, err := runTurn(t, m); err != nil || s.path != turn.PathHomeAssistant {
		t.Fatalf("without a full model: path %s, err %v", s.path, err)
	}
}
