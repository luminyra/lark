package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func lookup(string) (string, bool) { return "", false }

func TestVersion(t *testing.T) {
	var out bytes.Buffer
	if err := run(context.Background(), []string{"version"}, &out, lookup); err != nil || strings.TrimSpace(out.String()) == "" {
		t.Fatalf("version: %q, %v", out.String(), err)
	}
}

func TestCheck(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lark.yaml")
	config := `
apps: [{id: app-1}]
auth: {issuer: https://ward.test, jwks_url: https://ward.test/jwks}
ward: {url: https://ward.test}
database: {url: postgres://lark@localhost/lark}
`
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(context.Background(), []string{"check", "-config", path}, &out, lookup); err != nil || !strings.Contains(out.String(), "configuration ok: 1 apps") {
		t.Fatalf("check: %q, %v", out.String(), err)
	}
	if err := run(context.Background(), []string{"check", "-h"}, &out, lookup); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("help: %v", err)
	}
	if err := run(context.Background(), []string{"check", "-config", filepath.Join(t.TempDir(), "none.yaml")}, &out, lookup); err == nil {
		t.Fatal("missing file accepted")
	}
	if err := run(context.Background(), []string{"-config", filepath.Join(t.TempDir(), "none.yaml")}, &out, lookup); err == nil {
		t.Fatal("serve without a configuration")
	}
}
