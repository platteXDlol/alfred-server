package httpapi

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/platteXDlol/alfred-server/internal/weather"
)

// fakeGeocoding answers like Open-Meteo's geocoding API; only Zürich is known.
func fakeGeocoding(t *testing.T, status int) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case status != 0:
			w.WriteHeader(status)
		case r.URL.Query().Get("name") == "Zürich":
			_, _ = w.Write([]byte(`{"results":[{"name":"Zürich","latitude":47.36667,"longitude":8.55,"country":"Switzerland"}]}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)
	old := weather.GeocodingURL
	weather.GeocodingURL = srv.URL
	t.Cleanup(func() { weather.GeocodingURL = old })
}

// T22: a place name is geocoded on save; an unknown one is a field error and nothing changes.
func TestSettingsWeatherLocation(t *testing.T) {
	fakeGeocoding(t, 0)
	a := newTestAPI(t)
	c := a.loggedIn()

	r := a.do(c, "PATCH", "/settings", `{"weatherLocation": " Zürich "}`)
	want := "map[country:Switzerland latitude:47.36667 longitude:8.55 name:Zürich]"
	if expect(t, r, http.StatusOK, ""); fmt.Sprint(r.body["weatherLocation"]) != want {
		t.Fatalf("weatherLocation = %v", r.body["weatherLocation"])
	}
	fieldError(t, a.do(c, "PATCH", "/settings", `{"weatherLocation": "Atlantis-nowhere"}`), "weatherLocation")
	fieldError(t, a.do(c, "PATCH", "/settings", `{"weatherLocation": " "}`), "weatherLocation")
	fieldError(t, a.do(c, "PATCH", "/settings", `{"weatherLocation": 42}`), "weatherLocation")
	if got := a.do(c, "GET", "/settings", ""); fmt.Sprint(got.body["weatherLocation"]) != want {
		t.Fatalf("a rejected place changed the location: %v", got.body["weatherLocation"])
	}
	r = a.do(c, "PATCH", "/settings", `{"weatherLocation": null}`)
	if expect(t, r, http.StatusOK, ""); r.body["weatherLocation"] != nil {
		t.Fatalf("not cleared: %v", r.body["weatherLocation"])
	}
}

// Open-Meteo down: the owner learns it at the field, and nothing changes.
func TestSettingsWeatherLocationLookupFails(t *testing.T) {
	fakeGeocoding(t, http.StatusServiceUnavailable)
	a := newTestAPI(t)
	c := a.loggedIn()
	r := a.do(c, "PATCH", "/settings", `{"weatherLocation": "Zürich", "assistantName": "Jarvis"}`)
	fieldError(t, r, "weatherLocation")
	if got := a.do(c, "GET", "/settings", ""); got.body["assistantName"] != "Alfred" {
		t.Fatalf("a failed lookup still saved the rest: %v", got.body)
	}
}
