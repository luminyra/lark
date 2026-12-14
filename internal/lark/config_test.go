package lark

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/luminyra/beam/apns"
	"github.com/luminyra/beam/fcm"
	"github.com/luminyra/beam/wns"
	"github.com/luminyra/hail"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/silo"
	"github.com/luminyra/veto"
)

const minimal = `
apps:
  - id: app-1
    secret_key: sk
    webhook_secrets: [%s]
auth:
  issuer: https://ward.test
  jwks_url: https://ward.test/.well-known/jwks.json
ward:
  url: https://ward.test
database:
  url: postgres://lark@localhost/lark
`

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "lark.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func noEnv(string) (string, bool) { return "", false }

func TestLoad(t *testing.T) {
	secret := hail.NewSecret().Encode()
	path := writeConfig(t, strings.Replace(minimal, "%s", secret, 1))
	cfg, err := Load([]string{"-config", path}, noEnv, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Delivery.FullPushLimit != 200 || cfg.NATS.Subject != "chat" || cfg.Users.OnDelete != "remove" || cfg.IDs.Node != -1 ||
		cfg.Ward.TargetsTTL.Minutes() != 1 || cfg.Delivery.Concurrency != 4 || cfg.Push.Concurrency != 4 {
		t.Errorf("defaults %+v", cfg)
	}
	if ids := cfg.AppIDs(); len(ids) != 1 || ids[0] != "app-1" || cfg.SecretKeys()["app-1"] != "sk" {
		t.Errorf("apps %v", ids)
	}
	if secrets, err := cfg.WebhookSecrets(); err != nil || len(secrets["app-1"]) != 1 {
		t.Errorf("secrets %v, %v", secrets, err)
	}
	if _, err := Load([]string{"-h"}, noEnv, &bytes.Buffer{}); !errors.Is(err, flag.ErrHelp) {
		t.Errorf("help: %v", err)
	}
	if _, err := Load([]string{"-config", writeConfig(t, "apps: [\n")}, noEnv, &bytes.Buffer{}); err == nil {
		t.Error("bad YAML accepted")
	}
	if _, err := Load([]string{"-config", writeConfig(t, "nonsense: 1\n")}, noEnv, &bytes.Buffer{}); err == nil {
		t.Error("unknown key accepted")
	}
	program := Program(func(key string) (string, bool) {
		return map[string]string{"LARK_CONSUL_KEY": "lark/config", "LARK_CONSUL_ADDR": "127.0.0.1:1"}[key], key == "LARK_CONSUL_KEY" || key == "LARK_CONSUL_ADDR"
	})
	if len(program.Sources) != 1 {
		t.Error("no Consul source")
	}
	if Program(nil).Lookup == nil {
		t.Error("no lookup")
	}
}

func valid() Config {
	cfg := Config{
		Apps:     []App{{ID: "app", SecretKey: "sk"}},
		HTTP:     HTTP{Addr: ":8080", WebhookPath: "/hooks"},
		GRPC:     GRPC{Addr: ":9090"},
		Internal: Internal{Addr: ":9100"},
		Delivery: Delivery{FullPushLimit: 1, Interval: 1, BatchSize: 1, Concurrency: 1},
		Push:     Push{Interval: 1, Concurrency: 1},
		Groups:   Groups{MaxMembers: 2},
		Messages: Messages{MaxTextBytes: 1, MaxCustomBytes: 1},
		Filter:   Filter{Mode: "off"},
		Sync:     Sync{Margin: 1, Retention: 2, Housekeeping: 1},
		Users:    Users{OnDelete: "remove"},
		IDs:      IDs{Node: -1},
	}
	cfg.Database.URL = "postgres://x@y/z"
	return cfg
}

func TestValidate(t *testing.T) {
	if err := (&Config{}).Validate(); err == nil {
		t.Fatal("empty configuration accepted")
	}
	if cfg := valid(); cfg.Validate() != nil {
		t.Fatalf("valid: %v", cfg.Validate())
	}
	cases := map[string]func(*Config){
		"no apps":          func(c *Config) { c.Apps = nil },
		"bad app id":       func(c *Config) { c.Apps[0].ID = "a/b" },
		"twice":            func(c *Config) { c.Apps = append(c.Apps, c.Apps[0]) },
		"bad secret":       func(c *Config) { c.Apps[0].WebhookSecrets = []string{"nope"} },
		"apns":             func(c *Config) { c.Apps[0].Push.APNs = &apns.Config{} },
		"apns sandbox":     func(c *Config) { c.Apps[0].Push.APNsSandbox = &apns.Config{} },
		"fcm":              func(c *Config) { c.Apps[0].Push.FCM = &fcm.Config{} },
		"wns":              func(c *Config) { c.Apps[0].Push.WNS = &wns.Config{} },
		"push without key": func(c *Config) { c.Apps[0].SecretKey = ""; c.Apps[0].Push.FCM = &fcm.Config{} },
		"http addr":        func(c *Config) { c.HTTP.Addr = "x" },
		"internal addr":    func(c *Config) { c.Internal.Addr = "x" },
		"webhook path":     func(c *Config) { c.HTTP.WebhookPath = "hooks" },
		"full push limit":  func(c *Config) { c.Delivery.FullPushLimit = 0 },
		"interval":         func(c *Config) { c.Push.Interval = 0 },
		"concurrency":      func(c *Config) { c.Delivery.Concurrency = 0 },
		"pool":             func(c *Config) { c.Push.Concurrency = 19 },
		"max members":      func(c *Config) { c.Groups.MaxMembers = 1 },
		"text bytes":       func(c *Config) { c.Messages.MaxTextBytes = 0 },
		"windows":          func(c *Config) { c.Messages.RecallWindow = -1 },
		"filter words":     func(c *Config) { c.Filter.Mode = "mask" },
		"filter mode":      func(c *Config) { c.Filter.Mode = "loud" },
		"send rate":        func(c *Config) { c.Limits.SendRate = 1 },
		"sync":             func(c *Config) { c.Sync.Retention = 1 },
		"on delete":        func(c *Config) { c.Users.OnDelete = "keep" },
		"node":             func(c *Config) { c.IDs.Node = 1024 },
	}
	for name, change := range cases {
		cfg := valid()
		change(&cfg)
		var v *veto.Error
		if err := cfg.Validate(); !errors.As(err, &v) {
			t.Errorf("%s: %v", name, err)
		}
	}
	cfg := valid()
	cfg.Filter = Filter{Mode: "reject", Words: []string{"w.txt"}}
	cfg.Storage = &silo.Config{Bucket: "bucket", AccessKeyID: "k", SecretAccessKey: "s"}
	cfg.Internal.Disabled, cfg.Internal.Addr = true, ""
	if err := cfg.Validate(); err != nil {
		t.Errorf("filter on: %v", err)
	}
	cfg.Apps[0].WebhookSecrets = []string{"bad"}
	if _, err := cfg.WebhookSecrets(); err == nil {
		t.Error("bad webhook secret parsed")
	}
}

func TestUploadRules(t *testing.T) {
	rules := uploadRules(Uploads{Image: Upload{MaxSize: 5, ContentTypes: []string{"image/png"}}})
	if r := rules[chat.Image]; r.MaxSize != 5 || r.ContentTypes[0] != "image/png" {
		t.Errorf("image %+v", r)
	}
	if r := rules[chat.Video]; r.MaxSize != 200<<20 || r.ContentTypes[0] != "video/*" {
		t.Errorf("video %+v", r)
	}
	if r := rules[chat.File]; len(r.ContentTypes) != 0 {
		t.Errorf("file %+v", r)
	}
}

func TestWordLists(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("heck\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	live, err := wordLists(Filter{Words: []string{filepath.Join(dir, "*.txt")}})
	if err != nil || !live.Matcher().Contains("oh heck") {
		t.Fatalf("word lists: %v", err)
	}
	if _, err := wordLists(Filter{Words: []string{filepath.Join(dir, "none-*.txt")}}); err == nil {
		t.Error("missing word list accepted")
	}
}

func TestRunFailsWithoutNATS(t *testing.T) {
	secret := hail.NewSecret().Encode()
	path := writeConfig(t, strings.Replace(minimal, "%s", secret, 1)+"nats:\n  url: nats://127.0.0.1:1\ninternal:\n  disabled: true\n")
	var log bytes.Buffer
	err := Run(context.Background(), []string{"-config", path}, Options{Log: &log, Lookup: noEnv})
	if err == nil || !strings.Contains(err.Error(), "nats") {
		t.Fatalf("Run: %v", err)
	}
	if err := Run(context.Background(), []string{"-config", "/nonexistent"}, Options{Log: &log, Lookup: noEnv}); err == nil {
		t.Fatal("Run without a configuration")
	}
}

func TestSenders(t *testing.T) {
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(ec)
	p8 := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, _ = x509.MarshalPKCS8PrivateKey(rsaKey)
	credentials, _ := json.Marshal(map[string]string{
		"type": "service_account", "project_id": "p", "client_email": "a@p.iam.gserviceaccount.com",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), "token_uri": "https://oauth2.googleapis.com/token",
	})
	key := apns.Config{Topic: "com.example", TeamID: "ABCDE12345", KeyID: "ABCDE12345", Key: p8}
	cfg := valid()
	cfg.Apps = append(cfg.Apps, App{ID: "quiet"})
	cfg.Apps[0].Push = AppPush{
		APNs: &key, APNsSandbox: &key, FCM: &fcm.Config{Credentials: string(credentials)},
		WNS: &wns.Config{TenantID: "t", ClientID: "c", ClientSecret: "s"},
	}
	senders, err := (&process{cfg: cfg}).senders()
	if err != nil {
		t.Fatal(err)
	}
	if len(senders) != 1 || senders["app"] == nil {
		t.Fatalf("senders %v", senders)
	}
	for name, broken := range map[string]AppPush{
		"apns":         {APNs: &apns.Config{}},
		"apns_sandbox": {APNsSandbox: &apns.Config{}},
		"fcm":          {FCM: &fcm.Config{}},
		"wns":          {WNS: &wns.Config{}},
	} {
		cfg.Apps[0].Push = broken
		if _, err := (&process{cfg: cfg}).senders(); err == nil {
			t.Errorf("%s: broken provider accepted", name)
		}
	}
}
