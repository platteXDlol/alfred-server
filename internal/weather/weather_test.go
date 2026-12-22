package weather

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fake answers like Open-Meteo: /v1/search (geocoding) and /v1/forecast.
func fake(t *testing.T, status int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		q := r.URL.Query()
		switch r.URL.Path {
		case "/v1/search":
			if q.Get("name") != "Zürich" {
				_, _ = w.Write([]byte(`{"generationtime_ms":0.5}`))
				return
			}
			_, _ = w.Write([]byte(`{"results":[{"name":"Zürich","latitude":47.36667,"longitude":8.55,"country":"Switzerland"},{"name":"Zürich","country":"Other"}]}`))
		case "/v1/forecast":
			if q.Get("latitude") != "47.36667" || q.Get("longitude") != "8.55" || q.Get("timezone") != "auto" {
				http.Error(w, "bad query "+r.URL.RawQuery, http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{
				"current":{"temperature_2m":3.1,"apparent_temperature":0.4,"precipitation":0,"weather_code":3,"wind_speed_10m":12.2},
				"daily":{"time":["2026-12-21","2026-12-22","2026-12-23","2026-12-24"],
					"weather_code":[3,61,0,71],"temperature_2m_max":[5,6.5,4,1],"temperature_2m_min":[1,2,-1,-3],
					"precipitation_probability_max":[10,80,0,60],"precipitation_sum":[0,6.2,0,3]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestGeocodeTakesTheFirstMatch(t *testing.T) {
	srv := fake(t, 0)
	got, err := Geocode(context.Background(), srv.URL, " Zürich ")
	if err != nil || got != (Location{Name: "Zürich", Country: "Switzerland", Latitude: 47.36667, Longitude: 8.55}) {
		t.Fatalf("Geocode = %+v, %v", got, err)
	}
	if _, err := Geocode(context.Background(), srv.URL, "Atlantis-nowhere"); !errors.Is(err, ErrUnknownPlace) {
		t.Fatalf("unknown place: err = %v", err)
	}
	if _, err := Geocode(context.Background(), fake(t, 500).URL, "Zürich"); err == nil || errors.Is(err, ErrUnknownPlace) {
		t.Fatalf("server error: err = %v", err)
	}
}

// Current weather and the next 3 days, metric, with labels the model can use for "tomorrow".
func TestForecast(t *testing.T) {
	srv := fake(t, 0)
	got, err := Forecast(context.Background(), srv.URL, Location{Name: "Zürich", Country: "Switzerland", Latitude: 47.36667, Longitude: 8.55})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Zürich, Switzerland",
		"Now: 3.1 °C (feels like 0.4 °C), overcast, wind 12 km/h",
		"Today (Monday 2026-12-21): overcast, 1 to 5 °C, chance of precipitation 10 %, 0 mm",
		"Tomorrow (Tuesday 2026-12-22): slight rain, 2 to 6.5 °C, chance of precipitation 80 %, 6.2 mm",
		"Wednesday 2026-12-23: clear sky",
		"Thursday 2026-12-24: slight snow fall, -3 to 1 °C",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("forecast lacks %q:\n%s", want, got)
		}
	}
	if _, err := Forecast(context.Background(), fake(t, 503).URL, Location{}); err == nil {
		t.Fatal("want an error from a failing server")
	}
}
