package configured

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/platteXDlol/alfred-server/internal/llm"
	"github.com/platteXDlol/alfred-server/internal/weather"
)

// weatherTool is offered to the full model; Home Assistant's weather intent answers before it (fast path 1).
var weatherTool = llm.Tool{
	Name:        "weather",
	Description: "Current weather and the forecast for today and the next 3 days at the user's home (temperature, rain chance, wind).",
	Schema:      json.RawMessage(`{"type":"object","properties":{}}`),
}

// weather writes the forecast for the saved location to b; without one or when Open-Meteo
// fails, it tells the model so, and the turn still gets an answer.
func (m *Models) weather(ctx context.Context, b *strings.Builder) {
	if m.place == nil {
		b.WriteString("\nYou used the weather tool: no location is set. Tell the user to set one in Settings → Assistant.\n")
		return
	}
	wctx, cancel := context.WithTimeout(ctx, weather.TurnTimeout)
	forecast, err := weather.Forecast(wctx, weather.ForecastURL, *m.place)
	cancel()
	if err != nil {
		slog.Warn("weather forecast failed", "err", err)
		fmt.Fprintf(b, "\nYou used the weather tool: the weather is unavailable right now (%s). Tell the user briefly.\n", err)
		return
	}
	b.WriteString("\nYou used the weather tool:\n" + forecast)
}
