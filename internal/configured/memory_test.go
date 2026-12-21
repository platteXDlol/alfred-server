package configured

import (
	"context"
	"strings"
	"testing"

	"github.com/platteXDlol/alfred-server/internal/memory"
	"github.com/platteXDlol/alfred-server/internal/settings"
)

// memorySetup: no Home Assistant, no web search; the full model answers.
func memorySetup(t *testing.T) *world {
	t.Helper()
	w := newWorld(t, haNoHit)
	ctx := context.Background()
	if _, err := w.mem.Put(ctx, memory.User, "- Drinks his coffee black.\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.mem.Put(ctx, memory.Notes, "- Car service in January.\n"); err != nil {
		t.Fatal(err)
	}
	return w
}

// Both files are in the full model's prompt on every turn, as data, with the tool rule.
func TestMemoryInFullModelPrompt(t *testing.T) {
	w := memorySetup(t)
	if _, _, err := runTurn(t, load(t, w)); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"You are Jarvis", "USER.md", "Drinks his coffee black.", "MEMORY.md", "Car service in January.", "memory tool"} {
		if !strings.Contains(w.llmSystem, want) {
			t.Errorf("full model prompt lacks %q:\n%s", want, w.llmSystem)
		}
	}
}

// The fast model stays small: no memory in its prompt; the full model of the same turn has it.
func TestNoMemoryForFastModel(t *testing.T) {
	w := memorySetup(t)
	w.fastReply = fastHandOff
	st := complete()
	st.Models.FastModel = ref("prov_fast", "small", "")
	m, err := w.load(t, st, w.srv.URL+"/ha")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := runTurn(t, m); err != nil {
		t.Fatal(err)
	}
	if w.fastSystem == "" || strings.Contains(w.fastSystem, "coffee") || strings.Contains(w.fastSystem, "USER.md") {
		t.Errorf("fast model prompt = %q", w.fastSystem)
	}
	if !strings.Contains(w.llmSystem, "coffee") {
		t.Errorf("full model prompt = %q", w.llmSystem)
	}
}

// "Remember that …": the tool saves the line, the answer call has no tools and gets the result.
func TestMemoryToolAdds(t *testing.T) {
	w := memorySetup(t)
	w.llmMemory = `{"action":"add","file":"user","text":"Has a test on Friday."}`
	s, _, err := runTurn(t, load(t, w))
	if err != nil || s.text.String() != "From the model." {
		t.Fatalf("err %v, text %q (no filler for memory)", err, s.text.String())
	}
	d, _ := w.mem.Get(context.Background(), memory.User)
	if d.Content != "- Drinks his coffee black.\n- Has a test on Friday.\n" {
		t.Fatalf("USER.md = %q", d.Content)
	}
	if len(w.llmRequests) != 2 || !strings.HasPrefix(w.llmRequests[1], "tools 0: ") || !strings.Contains(w.llmRequests[1], "Saved") {
		t.Fatalf("requests %q", w.llmRequests)
	}
}

// "Forget X" and corrections; errors go back to the model, nothing changes.
func TestMemoryToolReplaceRemoveAndErrors(t *testing.T) {
	for _, c := range []struct{ args, wantFile, wantMsg string }{
		{`{"action":"replace","file":"user","old_text":"coffee","text":"Drinks his coffee with milk."}`, "- Drinks his coffee with milk.\n", "Saved"},
		{`{"action":"remove","file":"user","old_text":"coffee"}`, "", "Saved"},
		{`{"action":"remove","file":"user","old_text":"tea"}`, "- Drinks his coffee black.\n", "no line contains"},
		{`{"action":"add","file":"user","text":"` + strings.Repeat("x", 1400) + `"}`, "- Drinks his coffee black.\n", "Nothing was saved"},
		{`{"action":"shout","file":"user","text":"x"}`, "- Drinks his coffee black.\n", "action must be"},
		{`{"action":"add","file":"diary","text":"x"}`, "- Drinks his coffee black.\n", "file must be"},
		{`not json`, "- Drinks his coffee black.\n", "arguments"},
	} {
		w := memorySetup(t)
		w.llmMemory = c.args
		if _, _, err := runTurn(t, load(t, w)); err != nil {
			t.Fatal(err)
		}
		d, _ := w.mem.Get(context.Background(), memory.User)
		if d.Content != c.wantFile {
			t.Errorf("%s: USER.md = %q", c.args, d.Content)
		}
		if len(w.llmRequests) != 2 || !strings.Contains(w.llmRequests[1], c.wantMsg) {
			t.Errorf("%s: requests %q", c.args, w.llmRequests)
		}
	}
}

// Search and memory in one turn: both run, one filler, then one answer without tools,
// so nothing a web page says can reach the memory tool.
func TestSearchAndMemoryInOneTurn(t *testing.T) {
	w := memorySetup(t)
	w.search = settings.SearchConnection{Kind: "searxng", URL: w.srv.URL + "/searx"}
	w.llmSearch = "F1 champion 2026"
	w.llmMemory = `{"action":"add","file":"memory","text":"Bruce follows F1."}`
	s, _, err := runTurn(t, load(t, w))
	if err != nil || !strings.HasSuffix(s.text.String(), "From the model.") || s.text.String() == "From the model." {
		t.Fatalf("err %v, text %q", err, s.text.String())
	}
	if len(w.llmRequests) != 2 || !strings.HasPrefix(w.llmRequests[1], "tools 0: ") {
		t.Fatalf("requests %q", w.llmRequests)
	}
	for _, want := range []string{"Norris won", "Saved"} {
		if !strings.Contains(w.llmRequests[1], want) {
			t.Errorf("answer request lacks %q", want)
		}
	}
}
