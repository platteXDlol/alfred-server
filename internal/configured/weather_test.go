package configured

import (
	"strings"
	"testing"

	"github.com/platteXDlol/alfred-server/internal/turn"
	"github.com/platteXDlol/alfred-server/internal/weather"
)

var zurich = &weather.Location{Name: "Zürich", Country: "Switzerland", Latitude: 47.36667, Longitude: 8.55}

// weatherTurn asks the full model (no Home Assistant), which calls the weather tool.
func weatherTurn(t *testing.T, w *world, l *weather.Location, haURL string) *sink {
	t.Helper()
	w.llmWeather = true
	s := complete()
	s.WeatherLocation = l
	m, err := w.load(t, s, haURL)
	if err != nil {
		t.Fatal(err)
	}
	out, _, err := runTurn(t, m)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// T22: "Do I need an umbrella tomorrow?" – the answer request has tomorrow's rain chance.
func TestWeatherQuestion(t *testing.T) {
	w := newWorld(t, haNoHit)
	s := weatherTurn(t, w, zurich, "")
	if s.text.String() != "From the model." || s.path != turn.PathFullModel || w.meteoCalls != 1 {
		t.Fatalf("text %q, path %s, Open-Meteo calls %d", s.text.String(), s.path, w.meteoCalls)
	}
	if len(w.llmRequests) != 2 {
		t.Fatalf("requests %q", w.llmRequests)
	}
	for _, want := range []string{"Zürich, Switzerland", "Tomorrow (Tuesday 2026-12-22): slight rain", "chance of precipitation 80 %"} {
		if !strings.Contains(w.llmRequests[1], want) {
			t.Errorf("answer request lacks %q: %s", want, w.llmRequests[1])
		}
	}
}

// Without a location the model learns where to set one; Open-Meteo is not asked.
func TestWeatherWithoutLocation(t *testing.T) {
	w := newWorld(t, haNoHit)
	weatherTurn(t, w, nil, "")
	if w.meteoCalls != 0 || len(w.llmRequests) != 2 || !strings.Contains(w.llmRequests[1], "Settings → Assistant") {
		t.Fatalf("Open-Meteo calls %d, requests %q", w.meteoCalls, w.llmRequests)
	}
}

// Open-Meteo down: the turn still finishes, and the model says the weather is unavailable.
func TestWeatherUnavailable(t *testing.T) {
	w := newWorld(t, haNoHit)
	w.meteoStatus = 503
	s := weatherTurn(t, w, zurich, "")
	if s.text.String() != "From the model." || len(w.llmRequests) != 2 || !strings.Contains(w.llmRequests[1], "unavailable") {
		t.Fatalf("text %q, requests %q", s.text.String(), w.llmRequests)
	}
}

// Home Assistant answers first: Open-Meteo is not called.
func TestHomeAssistantAnswersTheWeather(t *testing.T) {
	w := newWorld(t, haDone)
	s := weatherTurn(t, w, zurich, w.srv.URL+"/ha")
	if s.path != turn.PathHomeAssistant || w.meteoCalls != 0 || len(w.llmRequests) != 0 {
		t.Fatalf("path %s, Open-Meteo calls %d, model requests %d", s.path, w.meteoCalls, len(w.llmRequests))
	}
}

// T28: text the model speaks before a tool call is not repeated: the answer round knows what was
// said, and the two parts are spoken with a space between them.
func TestToolCallTextIsNotRepeated(t *testing.T) {
	w := newWorld(t, haNoHit)
	w.llmToolText = "Let me check."
	s := weatherTurn(t, w, zurich, "")
	if got := s.text.String(); got != "Let me check. From the model." {
		t.Errorf("spoken %q", got)
	}
	if len(w.llmRequests) != 2 || !strings.Contains(w.llmRequests[1], "Let me check.") {
		t.Fatalf("requests %q", w.llmRequests)
	}
	// The last request without tools has no tool messages, so it says it in words.
	w = searchSetup(t)
	w.llmToolText = "Let me check."
	if s, _, err := runTurn(t, load(t, w)); err != nil || s.text.String() != "Let me check. From the model." {
		t.Errorf("err %v, spoken %q", err, s.text.String())
	}
	if !strings.Contains(w.llmRequests[1], `You already said: "Let me check."`) || !strings.Contains(w.llmRequests[1], "do not repeat") {
		t.Errorf("requests %q", w.llmRequests)
	}
}
