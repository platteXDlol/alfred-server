package provider

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/platteXDlol/alfred-server/internal/db"
	"github.com/platteXDlol/alfred-server/internal/secretbox"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	d, err := db.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	box, err := secretbox.New(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return NewStore(d, box)
}

func ptr[T any](v T) *T { return &v }

func TestCreateGetList(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()

	if list, err := s.List(ctx); err != nil || len(list) != 0 {
		t.Fatalf("List = %v, %v; want empty", list, err)
	}
	p, err := s.Create(ctx, Input{Name: "Ollama", Kind: OpenAI, BaseURL: "http://ollama:11434/v1/", APIKey: ptr("sk-123")})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(p.ID, "prov_") || p.Name != "Ollama" || p.Kind != OpenAI || !p.HasAPIKey {
		t.Fatalf("created = %+v", p)
	}
	if p.BaseURL != "http://ollama:11434/v1" {
		t.Errorf("BaseURL = %q, want trailing slash removed", p.BaseURL)
	}
	got, err := s.Get(ctx, p.ID)
	if err != nil || got != p {
		t.Fatalf("Get = %+v, %v; want %+v", got, err, p)
	}
	noKey, err := s.Create(ctx, Input{Name: "Anthropic", Kind: Anthropic, BaseURL: "https://api.anthropic.com", APIKey: ptr("")})
	if err != nil {
		t.Fatal(err)
	}
	if noKey.HasAPIKey {
		t.Error("empty apiKey must mean no key")
	}
	list, err := s.List(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("List = %v, %v", list, err)
	}
	if _, err := s.Get(ctx, "prov_missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get unknown = %v, want ErrNotFound", err)
	}
}

func TestKeyIsEncrypted(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	p, err := s.Create(ctx, Input{Name: "X", Kind: OpenAI, BaseURL: "http://x", APIKey: ptr("sk-very-secret")})
	if err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := s.db.QueryRow("SELECT api_key_enc FROM provider WHERE id = ?", p.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, "sk-very-secret") {
		t.Fatalf("key stored in plain text: %q", stored)
	}
	key, err := s.apiKey(ctx, p.ID)
	if err != nil || key != "sk-very-secret" {
		t.Fatalf("apiKey = %q, %v", key, err)
	}
}

func TestUpdate(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	p, err := s.Create(ctx, Input{Name: "X", Kind: OpenAI, BaseURL: "http://x", APIKey: ptr("sk-old")})
	if err != nil {
		t.Fatal(err)
	}

	// Omitted apiKey keeps the stored key.
	p, err = s.Update(ctx, p.ID, Patch{Name: ptr("Y"), BaseURL: ptr("http://y/")})
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "Y" || p.BaseURL != "http://y" || !p.HasAPIKey {
		t.Fatalf("after rename = %+v", p)
	}
	if key, _ := s.apiKey(ctx, p.ID); key != "sk-old" {
		t.Fatalf("key = %q, want kept", key)
	}

	p, err = s.Update(ctx, p.ID, Patch{SetAPIKey: true, APIKey: ptr("sk-new")})
	if err != nil {
		t.Fatal(err)
	}
	if key, _ := s.apiKey(ctx, p.ID); key != "sk-new" || p.Name != "Y" {
		t.Fatalf("key = %q, name = %q", key, p.Name)
	}

	// null removes the key.
	p, err = s.Update(ctx, p.ID, Patch{SetAPIKey: true})
	if err != nil {
		t.Fatal(err)
	}
	if p.HasAPIKey {
		t.Fatal("key not removed")
	}
	if key, err := s.apiKey(ctx, p.ID); err != nil || key != "" {
		t.Fatalf("apiKey after removal = %q, %v", key, err)
	}

	if _, err := s.Update(ctx, "prov_missing", Patch{Name: ptr("Z")}); !errors.Is(err, ErrNotFound) {
		t.Errorf("Update unknown = %v, want ErrNotFound", err)
	}
}

func TestDelete(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	p, err := s.Create(ctx, Input{Name: "X", Kind: OpenAI, BaseURL: "http://x"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get after delete = %v", err)
	}
	if err := s.Delete(ctx, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second Delete = %v, want ErrNotFound", err)
	}
}

func TestCheckBaseURL(t *testing.T) {
	for _, ok := range []string{"http://192.168.1.20:11434", "https://api.anthropic.com", "http://localhost:8000/v1", "http://ollama:11434/v1/"} {
		if msg := CheckBaseURL(ok); msg != "" {
			t.Errorf("CheckBaseURL(%q) = %q, want ok", ok, msg)
		}
	}
	for _, bad := range []string{"", "ollama:11434", "ftp://x", "http://", "http://user:pw@x", "http://x?a=1", "http://x#f", "not a url", "http://x/" + strings.Repeat("a", 2048)} {
		if CheckBaseURL(bad) == "" {
			t.Errorf("CheckBaseURL(%q) accepted", bad)
		}
	}
}

// Providers created within the same millisecond keep their creation order (not the random id order).
func TestListKeepsCreationOrderWithinOneMillisecond(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	var want []string
	for i := range 20 {
		p, err := s.Create(ctx, Input{Name: fmt.Sprintf("P%02d", i), Kind: OpenAI, BaseURL: "http://ollama:11434/v1", APIKey: ptr("")})
		if err != nil {
			t.Fatal(err)
		}
		want = append(want, p.ID)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE provider SET created_at = '2026-12-21T12:00:00.000Z'"); err != nil {
		t.Fatal(err)
	}
	list, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range list {
		got = append(got, p.ID)
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("order = %v, want creation order %v", got, want)
	}
}
