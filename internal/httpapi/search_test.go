package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func (a *testAPI) testSearch(c *http.Client) (ok bool, message string) {
	a.t.Helper()
	r := a.do(c, "POST", "/settings/search/test", "")
	expect(a.t, r, http.StatusOK, "")
	if strings.Contains(r.body["message"].(string), leakCanary) {
		a.t.Fatalf("message contains the API key: %v", r.body)
	}
	return r.body["ok"].(bool), r.body["message"].(string)
}

func TestSearchTest(t *testing.T) {
	a := newTestAPI(t)
	c := a.loggedIn()

	if ok, msg := a.testSearch(c); ok || !strings.Contains(msg, "not set up") {
		t.Errorf("not configured: ok=%v %q", ok, msg)
	}

	var gotKey string
	brave := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("X-Subscription-Token")
		_, _ = w.Write([]byte(`{"web":{"results":[{"title":"a","url":"https://a","description":"b"},{"title":"c","url":"https://c","description":"d"}]}}`))
	}))
	defer brave.Close()
	expect(t, a.do(c, "PATCH", "/settings", `{"search": {"kind": "brave", "url": "`+brave.URL+`", "apiKey": "`+leakCanary+`"}}`), http.StatusOK, "")
	if ok, msg := a.testSearch(c); !ok || msg != "Brave works: 2 results." || gotKey != leakCanary {
		t.Errorf("works: ok=%v %q, key sent %v", ok, msg, gotKey == leakCanary)
	}

	brave.Close()
	if ok, msg := a.testSearch(c); ok || !strings.Contains(msg, "Cannot reach Brave") {
		t.Errorf("down: ok=%v %q", ok, msg)
	}

	if _, err := a.db.Exec("UPDATE settings SET search_api_key_enc = 'v1:00:00'"); err != nil {
		t.Fatal(err)
	}
	if ok, msg := a.testSearch(c); ok || !strings.Contains(msg, "enter the API key again") {
		t.Errorf("unreadable key: ok=%v %q", ok, msg)
	}

	expect(t, a.do(a.client(), "POST", "/settings/search/test", ""), http.StatusUnauthorized, "unauthorized")
}
