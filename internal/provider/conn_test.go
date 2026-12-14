package provider

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestConnSendsAuthAndJoinsPaths(t *testing.T) {
	var got *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		if r.URL.Path == "/v1/fail" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	ctx := context.Background()

	for _, tc := range []struct {
		kind        Kind
		base        string
		header, val string
	}{
		{OpenAI, srv.URL + "/v1", "Authorization", "Bearer sk-1"},
		{OpenAI, srv.URL, "Authorization", "Bearer sk-1"},
		{Anthropic, srv.URL, "X-Api-Key", "sk-1"},
	} {
		res, err := NewConn(tc.kind, tc.base, "sk-1").Do(ctx, http.MethodPost, "/v1/audio/speech", "application/json", strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if got.URL.Path != "/v1/audio/speech" || got.Header.Get(tc.header) != tc.val || got.Header.Get("Content-Type") != "application/json" {
			t.Errorf("%s %s: path %s, headers %v", tc.kind, tc.base, got.URL.Path, got.Header)
		}
		if tc.kind == Anthropic && got.Header.Get("Anthropic-Version") == "" {
			t.Error("anthropic-version header missing")
		}
	}

	// No key: no auth header.
	res, err := NewConn(OpenAI, srv.URL, "").Do(ctx, http.MethodGet, "/v1/models", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if got.Header.Get("Authorization") != "" {
		t.Errorf("Authorization = %q without a key", got.Header.Get("Authorization"))
	}

	res, err = NewConn(OpenAI, srv.URL, "").Do(ctx, http.MethodGet, "/v1/fail", "", nil)
	if res != nil {
		_ = res.Body.Close()
	}
	if se, ok := errors.AsType[*StatusError](err); !ok || se.Code != http.StatusUnauthorized {
		t.Fatalf("err = %v, want StatusError 401", err)
	}
}

func TestStoreConn(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	if _, err := s.Conn(ctx, "prov_nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: err = %v", err)
	}
	p, err := s.Create(ctx, Input{Name: "A", Kind: Anthropic, BaseURL: "https://api.example", APIKey: ptr("sk-9")})
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.Conn(ctx, p.ID)
	if err != nil || c.Kind != Anthropic || c.key != "sk-9" || c.base != "https://api.example" {
		t.Fatalf("Conn = %+v, %v", c, err)
	}
	if _, err := s.db.Exec("UPDATE provider SET api_key_enc = 'v1:00:00' WHERE id = ?", p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Conn(ctx, p.ID); !errors.Is(err, ErrKeyUnreadable) {
		t.Fatalf("broken key: err = %v, want ErrKeyUnreadable", err)
	}
}
