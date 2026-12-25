package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"flag"
	"io"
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
	path := filepath.Join(t.TempDir(), "lark.toml")
	config := `
secrets = { key = "MDEyMzQ1Njc4OTAxMjM0NTY3ODkwMTIzNDU2Nzg5MDE=" }
auth = { issuer = "https://ward.test" }
database = { url = "postgres://lark@localhost/lark" }
`
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(context.Background(), []string{"check", "-config", path}, &out, lookup); err != nil || !strings.Contains(out.String(), "configuration ok") {
		t.Fatalf("check: %q, %v", out.String(), err)
	}
	if err := run(context.Background(), []string{"check", "-h"}, &out, lookup); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("help: %v", err)
	}
	if err := run(context.Background(), []string{"check", "-config", filepath.Join(t.TempDir(), "none.toml")}, &out, lookup); err == nil {
		t.Fatal("missing file accepted")
	}
	if err := run(context.Background(), []string{"-config", filepath.Join(t.TempDir(), "none.toml")}, &out, lookup); err == nil {
		t.Fatal("serve without a configuration")
	}
}

func TestKeygen(t *testing.T) {
	var out bytes.Buffer
	if err := run(context.Background(), []string{"keygen"}, &out, lookup); err != nil {
		t.Fatal(err)
	}
	if key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(out.String())); err != nil || len(key) != 32 {
		t.Fatalf("keygen printed %d bytes, %v", len(key), err)
	}
}

func TestUsage(t *testing.T) {
	for _, args := range [][]string{{"import"}, {"import", "-yes"}, {"import", filepath.Join(t.TempDir(), "none.toml")}, {"user"}, {"user", "delete"}} {
		if err := run(context.Background(), args, io.Discard, lookup); err == nil {
			t.Errorf("%v passed", args)
		}
	}
}
