package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/platteXDlol/alfred-server/internal/provider"
)

// thinkServer records the thinking switch of each request ("off", "unset"); with rejects it
// answers 400 to the switch, like a cloud API that does not know the field.
func thinkServer(t *testing.T, rejects bool) (string, *[]string) {
	t.Helper()
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Kwargs map[string]any `json:"chat_template_kwargs"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if v, ok := req.Kwargs["enable_thinking"]; ok && v == false {
			seen = append(seen, "off")
			if rejects {
				http.Error(w, `{"error":{"message":"Unknown parameter"}}`, http.StatusBadRequest)
				return
			}
		} else {
			seen = append(seen, "unset")
		}
		if r.URL.Path == "/v1/messages" {
			_, _ = w.Write([]byte("data: {\"type\":\"message_stop\"}\n\n"))
			return
		}
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"Hi\"}}]}\n\ndata: [DONE]\n\n"))
	}))
	t.Cleanup(srv.Close)
	return srv.URL, &seen
}

// T31: NoThinking switches reasoning off; a server that rejects the switch is asked again
// without it. Anthropic models only think when asked to, so nothing is sent there.
func TestNoThinking(t *testing.T) {
	for _, tc := range []struct {
		name       string
		kind       provider.Kind
		noThinking bool
		rejects    bool
		want       []string
	}{
		{"thinking allowed", provider.OpenAI, false, false, []string{"unset"}},
		{"off", provider.OpenAI, true, false, []string{"off"}},
		{"off but rejected", provider.OpenAI, true, true, []string{"off", "unset"}},
		{"anthropic", provider.Anthropic, true, false, []string{"unset"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			url, seen := thinkServer(t, tc.rejects)
			c := provider.NewConn(tc.kind, url, "")
			c.NoThinking = tc.noThinking
			if err := Stream(context.Background(), c, "m", "", []Message{{Role: "user", Content: "Hi"}}, func(string) error { return nil }); err != nil {
				t.Fatal(err)
			}
			if len(*seen) != len(tc.want) {
				t.Fatalf("requests %v, want %v", *seen, tc.want)
			}
			for i := range tc.want {
				if (*seen)[i] != tc.want[i] {
					t.Errorf("requests %v, want %v", *seen, tc.want)
				}
			}
		})
	}
}
