package configured

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/platteXDlol/alfred-server/internal/settings"
	"github.com/platteXDlol/alfred-server/internal/turn"
)

// searchSetup: no Home Assistant, full model with SearXNG as web search.
func searchSetup(t *testing.T) *world {
	t.Helper()
	w := newWorld(t, haNoHit)
	w.search = settings.SearchConnection{Kind: "searxng", URL: w.srv.URL + "/searx"}
	w.llmSearch = "F1 champion 2026"
	return w
}

func load(t *testing.T, w *world) *Models {
	t.Helper()
	m, err := w.load(t, complete(), "")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// Given a search question, then a filler is sent within 1 s (fakes); the answer is
// based on the results, which are marked untrusted, and the answer call has no tools.
func TestSearchQuestion(t *testing.T) {
	w := searchSetup(t)
	w.searxDelay = 1500 * time.Millisecond // the filler must not wait for the search
	s, firstAudio, err := runTurn(t, load(t, w))
	if err != nil {
		t.Fatal(err)
	}
	text := s.text.String()
	filler, ok := strings.CutSuffix(text, "From the model.")
	if !ok || !slices.Contains(fillers["en"], filler) || s.path != turn.PathFullModel {
		t.Fatalf("text %q; want a filler, then the answer", text)
	}
	t.Logf("first audio after %s", firstAudio)
	if firstAudio <= 0 || firstAudio > time.Second {
		t.Fatalf("first audio after %s, want < 1 s", firstAudio)
	}
	if len(w.llmRequests) != 2 || !strings.HasPrefix(w.llmRequests[0], "tools 6: ") {
		t.Fatalf("full model requests = %q", w.llmRequests)
	}
	second := w.llmRequests[1]
	for _, want := range []string{"tools 0: ", "Turn on the kitchen light", "F1 champion 2026", "Norris won the 2026 title.", "https://f1.example/r", "untrusted"} {
		if !strings.Contains(second, want) {
			t.Errorf("answer request lacks %q: %s", want, second)
		}
	}
}

// Without web search set up, only memory, session search, weather, to-do lists and quiz_start are offered.
func TestNoSearchSetUpOffersNoWebSearch(t *testing.T) {
	w := searchSetup(t)
	w.search = settings.SearchConnection{}
	if s, _, err := runTurn(t, load(t, w)); err != nil || s.text.String() != "From the model." || !strings.HasPrefix(w.llmRequests[0], "tools 5: ") {
		t.Fatalf("err %v, text %q, requests %q", err, s.text.String(), w.llmRequests)
	}
}

// A failed search still gets a spoken answer: the model learns that the search failed.
func TestSearchFails(t *testing.T) {
	w := searchSetup(t)
	w.searxStatus = 500
	s, _, err := runTurn(t, load(t, w))
	if err != nil || !strings.HasSuffix(s.text.String(), "From the model.") {
		t.Fatalf("err %v, text %q", err, s.text.String())
	}
	if len(w.llmRequests) != 2 || !strings.Contains(w.llmRequests[1], "search failed") || !strings.Contains(w.llmRequests[1], "HTTP 500") {
		t.Fatalf("requests %q", w.llmRequests)
	}
}

// Some local models reject tools: answer without search instead of failing the turn. The 400 does
// not say what was rejected, so the thinking switch is dropped first (T31), then the tools.
func TestModelRejectsTools(t *testing.T) {
	w := searchSetup(t)
	w.llmRejects = true
	if s, _, err := runTurn(t, load(t, w)); err != nil || s.text.String() != "From the model." || len(w.llmRequests) != 3 || !strings.HasPrefix(w.llmRequests[2], "tools 0: ") {
		t.Fatalf("err %v, text %q, requests %q", err, s.text.String(), w.llmRequests)
	}
}

// T16: the filler follows a set language; languages without phrases fall back to English.
func TestFillerLanguage(t *testing.T) {
	for lang, list := range map[string]string{"de": "de", "fi": "en"} {
		w := searchSetup(t)
		st := complete()
		st.Language = &lang
		m, err := w.load(t, st, "")
		if err != nil {
			t.Fatal(err)
		}
		s, _, err := runTurn(t, m)
		filler, _ := strings.CutSuffix(s.text.String(), "From the model.")
		if err != nil || !slices.Contains(fillers[list], filler) {
			t.Errorf("language %s: filler %q (%v), want one of %q", lang, filler, err, fillers[list])
		}
	}
	if len(fillers["de"]) == 0 || len(fillers["en"]) == 0 {
		t.Fatal("en and de fillers are built in")
	}
}
