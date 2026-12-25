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
secrets = { key = "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=" }
auth = { issuer = "https://ward.test" }
database = { url = "postgres://bell@127.0.0.1:1/bell?connect_timeout=1" }
`
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	for args, want := range map[string]string{
		"user":                  "usage: bell user delete",
		"user purge shop":       "usage: bell user delete",
		"user delete":           "name an app",
		"user delete -yes shop": "name an app",
		"user delete shop -config " + path + " an-id": "an-id",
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
secrets = { key = "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=" }
auth = { issuer = "https://ward.test" }
database = { url = "postgres://bell@127.0.0.1:1/bell?connect_timeout=1" }
`
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(context.Background(), []string{"check", "-config", path}, &out, lookup); err != nil || out.String() != "configuration ok\n" {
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
	// The sample needs a key of one's own.
	var out bytes.Buffer
	err := run(context.Background(), []string{"check", "-config", "../../deploy/bell.toml"}, &out, lookup)
	if err == nil || !strings.Contains(err.Error(), "secrets.key") {
		t.Fatalf("sample: %v", err)
	}
	var key bytes.Buffer
	if err := run(context.Background(), []string{"keygen"}, &key, lookup); err != nil {
		t.Fatal(err)
	}
	env := func(name string) (string, bool) { return strings.TrimSpace(key.String()), name == "BELL_SECRETS_KEY" }
	if err := run(context.Background(), []string{"check", "-config", "../../deploy/bell.toml"}, &out, env); err != nil {
		t.Errorf("with a new key: %v", err)
	}
}

func TestImport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.toml")
	if err := os.WriteFile(path, []byte("log = { level = \"info\" }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for args, want := range map[string]string{
		"import":                         "usage: bell import",
		"import -yes":                    "usage: bell import",
		"import " + path + " -templates": "usage: bell import",
		"import " + path:                 "nothing to import",
		"import " + path + "x":           "no such file",
	} {
		var out bytes.Buffer
		if err := run(t.Context(), strings.Fields(args), &out, lookup); err == nil || !strings.Contains(err.Error(), want) || out.Len() > 0 {
			t.Errorf("%s: %v, printed %q", args, err, &out)
		}
	}
}
