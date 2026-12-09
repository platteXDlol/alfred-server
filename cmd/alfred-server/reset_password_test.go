package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/platteXDlol/alfred-server/internal/auth"
	"github.com/platteXDlol/alfred-server/internal/db"
)

func TestResetPassword(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	getenv := func(k string) string {
		if k == "ALFRED_DATA_DIR" {
			return dir
		}
		return ""
	}
	var out bytes.Buffer

	if err := resetPassword(ctx, getenv, strings.NewReader("a brand new password\n"), &out); err == nil {
		t.Fatal("want error before setup")
	}

	d, err := db.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	svc := auth.New(d)
	token, err := svc.Setup(ctx, "bruce", "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}

	if err := resetPassword(ctx, getenv, strings.NewReader("short\n"), &out); err == nil {
		t.Fatal("want error for a too short password")
	}
	if err := resetPassword(ctx, getenv, strings.NewReader(""), &out); err == nil {
		t.Fatal("want error for empty input")
	}

	out.Reset()
	if err := resetPassword(ctx, getenv, strings.NewReader("a brand new password\n"), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"bruce"`) {
		t.Errorf("output %q should name the account", out.String())
	}
	if _, _, err := svc.Session(ctx, token); err == nil {
		t.Error("old session still valid after reset")
	}
	if _, err := svc.Login(ctx, "bruce", "a brand new password"); err != nil {
		t.Errorf("login with new password: %v", err)
	}
}
