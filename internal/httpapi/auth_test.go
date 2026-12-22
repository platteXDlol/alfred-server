package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/platteXDlol/alfred-server/internal/auth"
	"github.com/platteXDlol/alfred-server/internal/contracttest"
	"github.com/platteXDlol/alfred-server/internal/conversations"
	"github.com/platteXDlol/alfred-server/internal/db"
	"github.com/platteXDlol/alfred-server/internal/device"
	"github.com/platteXDlol/alfred-server/internal/flashcards"
	"github.com/platteXDlol/alfred-server/internal/memory"
	"github.com/platteXDlol/alfred-server/internal/provider"
	"github.com/platteXDlol/alfred-server/internal/secretbox"
	"github.com/platteXDlol/alfred-server/internal/settings"
	"github.com/platteXDlol/alfred-server/internal/turns"
	"github.com/platteXDlol/alfred-server/internal/voices"
)

const testPassword = "correct horse battery"

// testAPI is a contract-checked server on a fresh database.
type testAPI struct {
	t        *testing.T
	srv      *httptest.Server
	db       *sql.DB
	presence *fakePresence
	handler  http.Handler // without contract checks, for the WebSocket upgrade
	voices   *voices.Store
}

func newTestAPI(t *testing.T) *testAPI {
	t.Helper()
	dir := t.TempDir()
	d, err := db.Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	box, err := secretbox.New(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	presence := &fakePresence{online: map[string]bool{}}
	vs := voices.NewStore(d, dir)
	h := NewHandler("test", auth.New(d), provider.NewStore(d, box), device.NewStore(d), settings.NewStore(d, box), turns.NewStore(d), memory.NewStore(d), conversations.NewStore(d), vs, flashcards.NewStore(d), presence)
	return &testAPI{t: t, srv: contracttest.NewServer(t, h), db: d, presence: presence, handler: h, voices: vs}
}

// client returns an HTTP client with its own cookie jar (one browser).
func (a *testAPI) client() *http.Client {
	jar, err := cookiejar.New(nil)
	if err != nil {
		a.t.Fatal(err)
	}
	c := *a.srv.Client()
	c.Jar = jar
	return &c
}

type response struct {
	status int
	header http.Header
	body   map[string]any // JSON object answers
	list   []any          // JSON array answers
}

func (a *testAPI) do(c *http.Client, method, path, body string, header ...string) response {
	a.t.Helper()
	req, err := http.NewRequest(method, a.srv.URL+"/api/v1"+path, strings.NewReader(body))
	if err != nil {
		a.t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	res, err := c.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		a.t.Fatal(err)
	}
	r := response{status: res.StatusCode, header: res.Header}
	if len(raw) > 0 {
		target := any(&r.body)
		if raw[0] == '[' {
			target = &r.list
		}
		if err := json.Unmarshal(raw, target); err != nil {
			a.t.Fatalf("%s %s: body %q is not JSON: %v", method, path, raw, err)
		}
	}
	return r
}

func (a *testAPI) setup(c *http.Client) {
	a.t.Helper()
	if r := a.do(c, "POST", "/setup", `{"username":"bruce","password":"`+testPassword+`"}`); r.status != http.StatusCreated {
		a.t.Fatalf("setup: %d %v", r.status, r.body)
	}
}

func expect(t *testing.T, r response, status int, code string) {
	t.Helper()
	if r.status != status {
		t.Fatalf("status = %d, want %d (body %v)", r.status, status, r.body)
	}
	if code != "" && r.body["code"] != code {
		t.Fatalf("code = %v, want %s", r.body["code"], code)
	}
}

func fieldError(t *testing.T, r response, field string) {
	t.Helper()
	expect(t, r, http.StatusBadRequest, "invalid_input")
	fields, _ := r.body["fields"].(map[string]any)
	if fields[field] == nil {
		t.Fatalf("want a message for field %q, got %v", field, r.body)
	}
}

func cookieFrom(t *testing.T, r response) *http.Cookie {
	t.Helper()
	for _, line := range r.header.Values("Set-Cookie") {
		c, err := http.ParseSetCookie(line)
		if err == nil && c.Name == "alfred_session" {
			return c
		}
	}
	t.Fatalf("no alfred_session cookie in %v", r.header.Values("Set-Cookie"))
	return nil
}

// Acceptance (T4): after setup, POST /setup returns 409 and wrong credentials return 401.
func TestSetupAndLogin(t *testing.T) {
	a := newTestAPI(t)
	c := a.client()

	r := a.do(c, "GET", "/setup", "")
	expect(t, r, http.StatusOK, "")
	if r.body["setupRequired"] != true {
		t.Fatalf("setupRequired = %v, want true", r.body["setupRequired"])
	}

	r = a.do(c, "POST", "/setup", `{"username":"bruce","password":"`+testPassword+`"}`)
	expect(t, r, http.StatusCreated, "")
	if r.body["username"] != "bruce" {
		t.Fatalf("username = %v", r.body["username"])
	}
	cookie := cookieFrom(t, r)
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/" || cookie.Secure {
		t.Fatalf("cookie = %+v; want HttpOnly, SameSite=Strict, Path=/, not Secure over plain HTTP", cookie)
	}
	if cookie.MaxAge != int(auth.SessionTTL.Seconds()) {
		t.Fatalf("cookie Max-Age = %d, want %d", cookie.MaxAge, int(auth.SessionTTL.Seconds()))
	}
	if r := a.do(c, "GET", "/auth/me", ""); r.status != http.StatusOK || r.body["username"] != "bruce" {
		t.Fatalf("me after setup: %d %v", r.status, r.body)
	}
	if r := a.do(c, "GET", "/setup", ""); r.body["setupRequired"] != false {
		t.Fatalf("setupRequired after setup = %v", r.body["setupRequired"])
	}

	expect(t, a.do(c, "POST", "/setup", `{"username":"joker","password":"`+testPassword+`"}`), http.StatusConflict, "setup_done")

	other := a.client()
	expect(t, a.do(other, "POST", "/auth/login", `{"username":"bruce","password":"wrong password!"}`), http.StatusUnauthorized, "unauthorized")
	expect(t, a.do(other, "POST", "/auth/login", `{"username":"joker","password":"`+testPassword+`"}`), http.StatusUnauthorized, "unauthorized")
	expect(t, a.do(other, "GET", "/auth/me", ""), http.StatusUnauthorized, "unauthorized")

	r = a.do(other, "POST", "/auth/login", `{"username":"bruce","password":"`+testPassword+`"}`)
	expect(t, r, http.StatusOK, "")
	cookieFrom(t, r)
	if r := a.do(other, "GET", "/auth/me", ""); r.body["username"] != "bruce" {
		t.Fatalf("me after login: %d %v", r.status, r.body)
	}
}

func TestSetupValidatesInput(t *testing.T) {
	a := newTestAPI(t)
	c := a.client()
	fieldError(t, a.do(c, "POST", "/setup", `{"username":"bruce","password":"short"}`), "password")
	fieldError(t, a.do(c, "POST", "/setup", `{"username":"   ","password":"`+testPassword+`"}`), "username")
	fieldError(t, a.do(c, "POST", "/setup", `{"username":"`+strings.Repeat("b", 65)+`","password":"`+testPassword+`"}`), "username")
	expect(t, a.do(c, "POST", "/setup", `not json`), http.StatusBadRequest, "invalid_input")
	expect(t, a.do(c, "POST", "/setup", `{"username":"bruce","password":"`+strings.Repeat("x", 70<<10)+`"}`), http.StatusBadRequest, "invalid_input")
	if r := a.do(c, "GET", "/setup", ""); r.body["setupRequired"] != true {
		t.Fatal("invalid input must not complete setup")
	}
}

func TestRoutesNeedSession(t *testing.T) {
	a := newTestAPI(t)
	a.setup(a.client())
	c := a.client()
	expect(t, a.do(c, "GET", "/auth/me", ""), http.StatusUnauthorized, "unauthorized")
	expect(t, a.do(c, "POST", "/auth/logout", ""), http.StatusUnauthorized, "unauthorized")
	expect(t, a.do(c, "POST", "/auth/password", `{"currentPassword":"x","newPassword":"yyyyyyyyyyyy"}`), http.StatusUnauthorized, "unauthorized")
	expect(t, a.do(c, "GET", "/auth/me", "", "Cookie", "alfred_session=forged"), http.StatusUnauthorized, "unauthorized")
}

func TestLogout(t *testing.T) {
	a := newTestAPI(t)
	c := a.client()
	a.setup(c)
	r := a.do(c, "POST", "/auth/logout", "")
	expect(t, r, http.StatusNoContent, "")
	if cookie := cookieFrom(t, r); cookie.MaxAge >= 0 {
		t.Fatalf("logout cookie Max-Age = %d, want deletion", cookie.MaxAge)
	}
	expect(t, a.do(c, "GET", "/auth/me", ""), http.StatusUnauthorized, "unauthorized")
}

func TestChangePassword(t *testing.T) {
	a := newTestAPI(t)
	c := a.client()
	a.setup(c)
	other := a.client()
	expect(t, a.do(other, "POST", "/auth/login", `{"username":"bruce","password":"`+testPassword+`"}`), http.StatusOK, "")

	fieldError(t, a.do(c, "POST", "/auth/password", `{"currentPassword":"wrong password!","newPassword":"a brand new password"}`), "currentPassword")
	fieldError(t, a.do(c, "POST", "/auth/password", `{"currentPassword":"`+testPassword+`","newPassword":"short"}`), "newPassword")
	expect(t, a.do(c, "POST", "/auth/password", `{"currentPassword":"`+testPassword+`","newPassword":"a brand new password"}`), http.StatusNoContent, "")

	expect(t, a.do(c, "GET", "/auth/me", ""), http.StatusOK, "")
	expect(t, a.do(other, "GET", "/auth/me", ""), http.StatusUnauthorized, "unauthorized")
	expect(t, a.do(other, "POST", "/auth/login", `{"username":"bruce","password":"a brand new password"}`), http.StatusOK, "")
}

func TestLoginRateLimit(t *testing.T) {
	a := newTestAPI(t)
	a.setup(a.client())
	c := a.client()
	for range auth.MaxFailures {
		expect(t, a.do(c, "POST", "/auth/login", `{"username":"bruce","password":"wrong password!"}`), http.StatusUnauthorized, "unauthorized")
	}
	// Blocked now, even with the right password.
	expect(t, a.do(c, "POST", "/auth/login", `{"username":"bruce","password":"`+testPassword+`"}`), http.StatusTooManyRequests, "too_many_attempts")
}

func TestSecureCookieBehindHTTPSProxy(t *testing.T) {
	a := newTestAPI(t)
	r := a.do(a.client(), "POST", "/setup", `{"username":"bruce","password":"`+testPassword+`"}`, "X-Forwarded-Proto", "https")
	expect(t, r, http.StatusCreated, "")
	if !cookieFrom(t, r).Secure {
		t.Fatal("cookie must be Secure when the proxy says the client used HTTPS")
	}
}

func TestSessionRefreshRenewsCookie(t *testing.T) {
	a := newTestAPI(t)
	c := a.client()
	a.setup(c)

	if r := a.do(c, "GET", "/auth/me", ""); len(r.header.Values("Set-Cookie")) != 0 {
		t.Fatal("fresh session must not resend the cookie")
	}
	// Pretend the session was last extended two days ago.
	expires := time.Now().UTC().Add(auth.SessionTTL - 48*time.Hour).Format("2006-01-02T15:04:05.000Z")
	if _, err := a.db.Exec("UPDATE session SET expires_at = ?", expires); err != nil {
		t.Fatal(err)
	}
	r := a.do(c, "GET", "/auth/me", "")
	expect(t, r, http.StatusOK, "")
	if cookie := cookieFrom(t, r); cookie.MaxAge != int(auth.SessionTTL.Seconds()) {
		t.Fatalf("renewed cookie Max-Age = %d", cookie.MaxAge)
	}
}

func TestSecureCookieOverTLS(t *testing.T) {
	d, err := db.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	srv := httptest.NewTLSServer(NewHandler("test", auth.New(d), nil, nil, nil, nil, nil, nil, nil, nil, nil))
	defer srv.Close()

	res, err := srv.Client().Post(srv.URL+"/api/v1/setup", "application/json",
		strings.NewReader(`{"username":"bruce","password":"`+testPassword+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d", res.StatusCode)
	}
	if !cookieFrom(t, response{header: res.Header}).Secure {
		t.Fatal("cookie must be Secure over TLS")
	}
}

func TestExpiredSessionIsRejected(t *testing.T) {
	a := newTestAPI(t)
	c := a.client()
	a.setup(c)
	if _, err := a.db.Exec("UPDATE session SET expires_at = '2000-01-01T00:00:00.000Z'"); err != nil {
		t.Fatal(err)
	}
	r := a.do(c, "GET", "/auth/me", "")
	expect(t, r, http.StatusUnauthorized, "unauthorized")
	if len(r.header.Values("Set-Cookie")) != 0 {
		t.Fatal("expired session must not get a renewed cookie")
	}
}
