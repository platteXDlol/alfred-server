// Package weather asks Open-Meteo (free, no API key) for a place's coordinates and its
// forecast. Only the place name (when saving) and the coordinates leave the house.
package weather

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Open-Meteo's addresses; tests point them at a fake.
var (
	GeocodingURL = "https://geocoding-api.open-meteo.com"
	ForecastURL  = "https://api.open-meteo.com"
)

// Time limits: a weather question must never make Alfred hang.
const (
	TurnTimeout = 3 * time.Second // inside a voice turn
	SaveTimeout = 5 * time.Second // geocoding when the owner saves a location
)

const maxBody = 1 << 20

// ErrUnknownPlace means Open-Meteo knows no place with that name.
var ErrUnknownPlace = errors.New("unknown place")

// Location is a geocoded place (contract: WeatherLocation).
type Location struct {
	Name      string  `json:"name"`
	Country   string  `json:"country"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

// Geocode returns the first place Open-Meteo finds for name.
func Geocode(ctx context.Context, baseURL, name string) (Location, error) {
	q := url.Values{"name": {strings.TrimSpace(name)}, "count": {"1"}, "language": {"en"}, "format": {"json"}}
	var body struct{ Results []Location }
	if err := get(ctx, baseURL+"/v1/search?"+q.Encode(), &body); err != nil {
		return Location{}, err
	}
	if len(body.Results) == 0 {
		return Location{}, ErrUnknownPlace
	}
	return body.Results[0], nil
}

// Forecast returns the current weather and the next 3 days at l as text for the model (metric).
func Forecast(ctx context.Context, baseURL string, l Location) (string, error) {
	q := url.Values{
		"latitude":      {strconv.FormatFloat(l.Latitude, 'f', -1, 64)},
		"longitude":     {strconv.FormatFloat(l.Longitude, 'f', -1, 64)},
		"current":       {"temperature_2m,apparent_temperature,precipitation,weather_code,wind_speed_10m"},
		"daily":         {"weather_code,temperature_2m_max,temperature_2m_min,precipitation_probability_max,precipitation_sum"},
		"timezone":      {"auto"},
		"forecast_days": {"4"},
	}
	var f struct {
		Current struct {
			Temperature float64 `json:"temperature_2m"`
			Apparent    float64 `json:"apparent_temperature"`
			Code        int     `json:"weather_code"`
			Wind        float64 `json:"wind_speed_10m"`
		}
		Daily struct {
			Time   []string  `json:"time"`
			Code   []int     `json:"weather_code"`
			Max    []float64 `json:"temperature_2m_max"`
			Min    []float64 `json:"temperature_2m_min"`
			Chance []float64 `json:"precipitation_probability_max"`
			Sum    []float64 `json:"precipitation_sum"`
		}
	}
	if err := get(ctx, baseURL+"/v1/forecast?"+q.Encode(), &f); err != nil {
		return "", err
	}
	c, d := f.Current, f.Daily
	var b strings.Builder
	fmt.Fprintf(&b, "Weather for %s, %s (Open-Meteo, metric):\n", l.Name, l.Country)
	fmt.Fprintf(&b, "Now: %s °C (feels like %s °C), %s, wind %.0f km/h.\n", num(c.Temperature), num(c.Apparent), describe(c.Code), c.Wind)
	for i, day := range d.Time {
		if i >= len(d.Code) || i >= len(d.Max) || i >= len(d.Min) || i >= len(d.Chance) || i >= len(d.Sum) {
			break
		}
		label := day
		if t, err := time.Parse(time.DateOnly, day); err == nil {
			label = t.Weekday().String() + " " + day
		}
		switch i {
		case 0:
			label = "Today (" + label + ")"
		case 1:
			label = "Tomorrow (" + label + ")"
		}
		fmt.Fprintf(&b, "%s: %s, %s to %s °C, chance of precipitation %s %%, %s mm.\n",
			label, describe(d.Code[i]), num(d.Min[i]), num(d.Max[i]), num(d.Chance[i]), num(d.Sum[i]))
	}
	return b.String(), nil
}

// num drops a needless ".0": 5 instead of 5.0, but 6.5 stays.
func num(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func get(ctx context.Context, address string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("Open-Meteo is not reachable: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Open-Meteo answered HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(into); err != nil {
		return fmt.Errorf("Open-Meteo sent an unreadable answer: %w", err)
	}
	return nil
}

// describe names a WMO weather code (Open-Meteo's weather_code).
func describe(code int) string {
	if s, ok := codes[code]; ok {
		return s
	}
	return "weather code " + strconv.Itoa(code)
}

var codes = map[int]string{
	0: "clear sky", 1: "mainly clear", 2: "partly cloudy", 3: "overcast",
	45: "fog", 48: "freezing fog",
	51: "light drizzle", 53: "drizzle", 55: "dense drizzle", 56: "freezing drizzle", 57: "dense freezing drizzle",
	61: "slight rain", 63: "rain", 65: "heavy rain", 66: "freezing rain", 67: "heavy freezing rain",
	71: "slight snow fall", 73: "snow fall", 75: "heavy snow fall", 77: "snow grains",
	80: "slight rain showers", 81: "rain showers", 82: "violent rain showers",
	85: "slight snow showers", 86: "heavy snow showers",
	95: "thunderstorm", 96: "thunderstorm with slight hail", 99: "thunderstorm with heavy hail",
}
