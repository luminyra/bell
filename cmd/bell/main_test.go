package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/luminyra/srv"
)

func lookup(string) (string, bool) { return "", false }

func TestVersion(t *testing.T) {
	var out bytes.Buffer
	if err := run(context.Background(), []string{"version"}, &out, lookup); err != nil || strings.TrimSpace(out.String()) == "" {
		t.Fatalf("version: %q, %v", out.String(), err)
	}
}

func TestUserDelete(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bell.toml")
	config := `
apps = [{ id = "shop", keys = ["bk_0123456789abcdef0123456789abcdef"] }]
auth = { issuer = "https://ward.test" }
database = { url = "postgres://bell@localhost/bell" }
`
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	for args, want := range map[string]string{
		"user":                  "usage: bell user delete",
		"user purge shop":       "usage: bell user delete",
		"user delete":           "name an app",
		"user delete -yes shop": "name an app",
		"user delete shop -config " + path + " an-id":                   "an-id",
		"user delete shop -email a@b.c -config " + path:                 "name one ID",
		"user delete shop one two --phone=+15550001111 -config " + path: "name one ID",
		"user delete shop one -email -config " + path:                   "-email needs a value",
		"user delete shop one -phone":                                   "-phone needs a value",
		"user delete shop one -email=a@b.c -config " + path:             `"shop" has no secret_key`,
		"user delete blog -config " + path:                              `no app "blog"`,
		"user delete shop -yes -config " + path:                         `"shop" has no secret_key`,
	} {
		var out bytes.Buffer
		err := run(t.Context(), strings.Fields(args), &out, lookup)
		if err == nil || !strings.Contains(err.Error(), want) || out.Len() > 0 || reflect.TypeOf(err) != reflect.TypeOf(srv.UsageError(err)) {
			t.Errorf("%s: %v, printed %q", args, err, &out)
		}
	}
}

func TestCheck(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bell.toml")
	config := `
apps = [{ id = "shop", keys = ["bk_0123456789abcdef0123456789abcdef"] }]
auth = { issuer = "https://ward.test" }
database = { url = "postgres://bell@localhost/bell" }
templates = { categories = [{ name = "orders" }], list = [{ name = "order.shipped", category = "orders", channels = ["inbox"] }] }
`
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	// The template has no text.
	if err := run(context.Background(), []string{"check", "-config", path}, &out, lookup); err == nil || !strings.Contains(err.Error(), "order.shipped.inbox.title") {
		t.Fatalf("check without texts: %v", err)
	}
	texts := filepath.Join(dir, "texts")
	if err := os.MkdirAll(texts, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(texts, "en.toml"), []byte("order = { shipped = { inbox = { title = \"Shipped\" } } }"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(config, "templates = { ", "templates = { dir = \""+texts+"\", ", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(context.Background(), []string{"check", "-config", path}, &out, lookup); err != nil || !strings.Contains(out.String(), "configuration ok: 1 apps") {
		t.Fatalf("check: %q, %v", out.String(), err)
	}
	if err := run(context.Background(), []string{"check", "-h"}, &out, lookup); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("help: %v", err)
	}
	if err := run(context.Background(), []string{"check", "-config", filepath.Join(dir, "none.toml")}, &out, lookup); err == nil {
		t.Fatal("missing file accepted")
	}
	if err := run(context.Background(), []string{"-config", filepath.Join(dir, "none.toml")}, &out, lookup); err == nil {
		t.Fatal("serve without a configuration")
	}
}

func TestSample(t *testing.T) {
	// The sample needs its app filled in.
	var out bytes.Buffer
	err := run(context.Background(), []string{"check", "-config", "../../deploy/bell.toml"}, &out, lookup)
	if err == nil || !strings.Contains(err.Error(), "apps[0].id") {
		t.Fatalf("sample: %v", err)
	}
}
