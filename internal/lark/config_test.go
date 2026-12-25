package lark

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/hail"
	"github.com/luminyra/lark/internal/domain/chat"
	pier "github.com/luminyra/pier/api"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/silo"
	"github.com/luminyra/veto"
)

const minimal = `
secrets = { key = "MDEyMzQ1Njc4OTAxMjM0NTY3ODkwMTIzNDU2Nzg5MDE=" }
auth = { issuer = "https://ward.test", jwks_url = "https://ward.internal/.well-known/jwks.json" }
ward = { address = "ward.internal:9090", webhook = { secrets = ["%s"] } }
database = { url = "postgres://lark@localhost/lark" }
`

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "lark.toml")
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
		cfg.Ward.TargetsTTL.Minutes() != 1 || cfg.Delivery.Concurrency != 4 || cfg.Push.Concurrency != 4 || cfg.Push.MaxWait != time.Hour ||
		cfg.Attributes.MaxCount != 16 || cfg.Groups.ClientIDRetention != 720*time.Hour || cfg.Streams.IdleTimeout.Minutes() != 1 || len(cfg.Users.MachinePrefixes) != 1 || cfg.Users.MachinePrefixes[0] != "machine_" {
		t.Errorf("defaults %+v", cfg)
	}
	if e := cfg.Events; e.Enabled || e.SubjectPrefix != "lark.events" || e.Stream != "LARK_EVENTS" || e.MaxAge.Hours() != 168 || !e.IncludeContent ||
		e.Interval.Seconds() != 1 || e.Concurrency != 2 || e.Retention.Hours() != 1 {
		t.Errorf("events %+v", e)
	}
	if s := cfg.Search; s.Enabled || s.Timeout != 3*time.Second || s.Interval != 10*time.Second || s.BatchSize != 200 || cfg.Limits.SearchRate != 30 || cfg.Limits.SearchWindow != 10*time.Second {
		t.Errorf("search %+v %+v", s, cfg.Limits)
	}
	if k := cfg.Console; k.App != "" || !slices.Equal(k.AdminRoles, []string{"lark.admin"}) || !slices.Equal(k.SettingsRoles, []string{"lark.settings"}) || !slices.Equal(k.ViewerRoles, []string{"lark.viewer"}) || k.AuditRetention != 8760*time.Hour {
		t.Errorf("console %+v", k)
	}
	if cfg.Limits.ReportRate != 10 || cfg.Limits.ReportWindow != time.Minute {
		t.Errorf("limits %+v", cfg.Limits)
	}
	if e := cfg.Ward.Events; e.Disabled || e.Stream != "WARD_EVENTS" || e.SubjectPrefix != "ward.events" || e.Group != "lark" || cfg.Ward.Webhook.Path != "/hooks/ward" || !cfg.Ward.Webhook.Configured() {
		t.Errorf("ward %+v", cfg.Ward)
	}
	if cfg.NATS.RPCPrefix != pier.DefaultRPCPrefix || cfg.NATS.PushPrefix != pier.DefaultPushPrefix || cfg.NATS.RoutesBucket != pier.DefaultRoutesBucket {
		t.Errorf("pier's defaults differ: %+v", cfg.NATS)
	}
	if _, err := Load([]string{"-h"}, noEnv, &bytes.Buffer{}); !errors.Is(err, flag.ErrHelp) {
		t.Errorf("help: %v", err)
	}
	if _, err := Load([]string{"-config", writeConfig(t, "apps = [\n")}, noEnv, &bytes.Buffer{}); err == nil {
		t.Error("bad TOML accepted")
	}
	// What moved to the database is refused, for nobody to think that it holds.
	for _, old := range []string{"apps = [{ id = \"app-1\" }]\n", "groups = { max_members = 5 }\n", "messages = { recall_window = \"1h\" }\n", "filter = { mode = \"off\" }\n", "push = { hide_previews = true }\n"} {
		if _, err := Load([]string{"-config", writeConfig(t, strings.Replace(minimal, "%s", secret, 1)+old)}, noEnv, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "unknown key") {
			t.Errorf("%s accepted: %v", old, err)
		}
	}
	if _, err := Load([]string{"-config", writeConfig(t, "nonsense = 1\n")}, noEnv, &bytes.Buffer{}); err == nil {
		t.Error("unknown key accepted")
	}
	program, triggers := Program(func(key string) (string, bool) {
		return map[string]string{"LARK_CONSUL_KEY": "lark/config", "LARK_CONSUL_ADDR": "127.0.0.1:1"}[key], key == "LARK_CONSUL_KEY" || key == "LARK_CONSUL_ADDR"
	})
	if len(program.Sources) != 1 || len(triggers) != 1 {
		t.Error("no Consul source")
	}
	if p, _ := Program(nil); p.Lookup == nil {
		t.Error("no lookup")
	}
	live, err := WatchConfig([]string{"-config", path}, noEnv, &bytes.Buffer{})
	if err != nil || live.Get().Auth.Issuer != "https://ward.test" {
		t.Fatalf("watch: %v", err)
	}
	if _, err := WatchConfig([]string{"-config", writeConfig(t, "nonsense = 1\n")}, noEnv, &bytes.Buffer{}); err == nil {
		t.Error("unknown key watched")
	}
}

func valid() Config {
	cfg := Config{
		Auth: Auth{Issuer: "https://ward.test"},
		Ward: Ward{
			Address: "ward:9090", Timeout: 1, TargetsTTL: 1, TargetsCapacity: 1,
			Events:  WardEvents{Stream: "WARD_EVENTS", SubjectPrefix: "ward.events", Group: "lark"},
			Webhook: Webhook{Path: "/hooks"},
		},
		NATS:       NATS{URL: "nats://nats:4222"},
		HTTP:       HTTP{Addr: ":8080"},
		GRPC:       GRPC{Addr: ":9090"},
		Internal:   Internal{Addr: ":9100"},
		Delivery:   Delivery{FullPushLimit: 1, Interval: 1, BatchSize: 1, Concurrency: 1},
		Push:       Push{Interval: 1, Concurrency: 1, MaxWait: 1},
		Groups:     Groups{ClientIDRetention: 1},
		Messages:   Messages{MaxTextBytes: 1, MaxCustomBytes: 1, MaxMentions: 1},
		Attributes: Attributes{MaxCount: 1, MaxKeyBytes: 1, MaxValueBytes: 1},
		Streams:    Streams{IdleTimeout: 1, Sweep: 1, Retention: 1, MaxActive: 1},
		Sync:       Sync{Margin: 1, Retention: 2, Housekeeping: 1},
		Users:      Users{OnDelete: "remove"},
		IDs:        IDs{Node: -1},
	}
	cfg.Database.URL = "postgres://x@y/z"
	cfg.Secrets.Key = safe.GenerateKey()
	return cfg
}

// eventsOn is events with their defaults, turned on.
func eventsOn() Events {
	return Events{Enabled: true, SubjectPrefix: "lark.events", Stream: "LARK_EVENTS", MaxAge: 1, IncludeContent: true, Interval: 1, Concurrency: 2}
}

// consoleOn is a console.
func consoleOn() Console {
	return Console{App: "console", AdminRoles: []string{"lark.admin"}, CORSOrigins: []string{"https://c.example.com"}, AuditRetention: 1}
}

func TestValidate(t *testing.T) {
	if cfg := valid(); func() error {
		cfg.Console = consoleOn()
		return cfg.Validate()
	}() != nil {
		t.Fatalf("console on: %v", cfg.Validate())
	}
	if err := (&Config{}).Validate(); err == nil {
		t.Fatal("empty configuration accepted")
	}
	if cfg := valid(); cfg.Validate() != nil {
		t.Fatalf("valid: %v", cfg.Validate())
	}
	if cfg := valid(); func() error { cfg.Events = eventsOn(); return cfg.Validate() }() != nil {
		t.Fatalf("events on: %v", cfg.Validate())
	}
	// Events that are off are not checked.
	if cfg := valid(); func() error { cfg.Events.Concurrency = 18; return cfg.Validate() }() != nil {
		t.Fatalf("events off: %v", cfg.Validate())
	}
	if cfg := valid(); func() error { cfg.Ward.Address = "disc:///ward"; cfg.Discovery.Enabled = true; return cfg.Validate() }() != nil {
		t.Fatalf("discovered ward: %v", cfg.Validate())
	}
	if cfg := valid(); func() error { cfg.Ward.Address = ""; return cfg.Validate() }() != nil {
		t.Fatalf("without ward's address: %v", cfg.Validate())
	}
	cases := map[string]func(*Config){
		"no secrets key":    func(c *Config) { c.Secrets.Key = "" },
		"secrets key":       func(c *Config) { c.Secrets.Key = "short" },
		"issuer":            func(c *Config) { c.Auth.Issuer = "ward" },
		"jwks url":          func(c *Config) { c.Auth.JWKSURL = "ftp://x" },
		"jwks over http":    func(c *Config) { c.Auth.JWKSURL = "http://ward.internal/.well-known/jwks.json" },
		"jwks":              func(c *Config) { c.Auth.JWKS.TTL = -1 },
		"leeway":            func(c *Config) { c.Auth.Leeway = -1 },
		"gateway secret":    func(c *Config) { c.Auth.GatewaySecrets = []string{"c2hvcnQ="} },
		"ward address":      func(c *Config) { c.Ward.Address = "ward" },
		"ward undiscovered": func(c *Config) { c.Ward.Address = "disc:///ward" },
		"ward service":      func(c *Config) { c.Ward.Address = "disc:///"; c.Discovery.Enabled = true },
		"ward timeout":      func(c *Config) { c.Ward.Timeout = 0 },
		"targets":           func(c *Config) { c.Ward.TargetsCapacity = 0 },
		"stream":            func(c *Config) { c.Ward.Events.Stream = "a.b" },
		"subject prefix":    func(c *Config) { c.Ward.Events.SubjectPrefix = "ward.>" },
		"group":             func(c *Config) { c.Ward.Events.Group = "" },
		"webhook secret":    func(c *Config) { c.Ward.Webhook.Secrets = []string{"nope"} },
		"app secret":        func(c *Config) { c.Ward.Webhook.AppSecrets = map[string][]string{"app": {"nope"}} },
		"webhook internal": func(c *Config) {
			c.Ward.Webhook.Secrets = []string{hail.NewSecret().Encode()}
			c.Internal.Disabled = true
		},
		"nats host":        func(c *Config) { c.NATS.URL = "nats" },
		"no nats":          func(c *Config) { c.NATS.URL = "" },
		"http addr":        func(c *Config) { c.HTTP.Addr = "x" },
		"internal addr":    func(c *Config) { c.Internal.Addr = "x" },
		"webhook path":     func(c *Config) { c.Ward.Webhook.Path = "hooks" },
		"full push limit":  func(c *Config) { c.Delivery.FullPushLimit = 0 },
		"interval":         func(c *Config) { c.Push.Interval = 0 },
		"push wait":        func(c *Config) { c.Push.MaxWait = 0 },
		"concurrency":      func(c *Config) { c.Delivery.Concurrency = 0 },
		"pool":             func(c *Config) { c.Push.Concurrency = 19 },
		"client group ids": func(c *Config) { c.Groups.ClientIDRetention = 0 },
		"text bytes":       func(c *Config) { c.Messages.MaxTextBytes = 0 },
		"mentions":         func(c *Config) { c.Messages.MaxMentions = 0 },
		"send rate":        func(c *Config) { c.Limits.SendRate = 1 },
		"typing rate":      func(c *Config) { c.Limits.TypingRate = -1 },
		"search rate":      func(c *Config) { c.Limits.SearchRate = 1 },
		"search timeout":   func(c *Config) { c.Search = Search{Enabled: true, Interval: 1, BatchSize: 1} },
		"search batch":     func(c *Config) { c.Search = Search{Enabled: true, Timeout: 1, Interval: 1, BatchSize: 1001} },
		"sync":             func(c *Config) { c.Sync.Retention = 1 },
		"on delete":        func(c *Config) { c.Users.OnDelete = "keep" },
		"attributes":       func(c *Config) { c.Attributes.MaxKeyBytes = 0 },
		"streams":          func(c *Config) { c.Streams.IdleTimeout = 0 },
		"append rate":      func(c *Config) { c.Streams.AppendRate = 1 },
		"machine prefix":   func(c *Config) { c.Users.MachinePrefixes = []string{"agent :"} },
		"insecure ward":    func(c *Config) { c.Identity.Enabled, c.Ward.Insecure = true, true },
		"node":             func(c *Config) { c.IDs.Node = 1024 },
		"events prefix":    func(c *Config) { c.Events = eventsOn(); c.Events.SubjectPrefix = "lark.*" },
		"events stream":    func(c *Config) { c.Events = eventsOn(); c.Events.Stream = "" },
		"events max age":   func(c *Config) { c.Events = eventsOn(); c.Events.MaxAge = -1 },
		"events interval":  func(c *Config) { c.Events = eventsOn(); c.Events.Interval = 0 },
		"events pool":      func(c *Config) { c.Events = eventsOn(); c.Events.Concurrency = 18 },
		"report rate":      func(c *Config) { c.Limits.ReportRate = 1 },
		"console app":      func(c *Config) { c.Console = consoleOn(); c.Console.App = "a/b" },
		"console off":      func(c *Config) { c.Console.CORSOrigins = []string{"https://c.example.com"} },
		"console role":     func(c *Config) { c.Console = consoleOn(); c.Console.ViewerRoles = []string{" "} },
		"console no roles": func(c *Config) { c.Console = consoleOn(); c.Console.AdminRoles = nil },
		"console any":      func(c *Config) { c.Console = consoleOn(); c.Console.CORSOrigins = []string{"*"} },
		"console wildcard": func(c *Config) { c.Console = consoleOn(); c.Console.CORSOrigins = []string{"https://*.example.com"} },
		"console path":     func(c *Config) { c.Console = consoleOn(); c.Console.CORSOrigins = []string{"https://c.example.com/"} },
		"console audit":    func(c *Config) { c.Console = consoleOn(); c.Console.AuditRetention = 0 },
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
	cfg.Storage = &silo.Config{Bucket: "bucket", AccessKeyID: "k", SecretAccessKey: "s"}
	cfg.Internal.Disabled, cfg.Internal.Addr = true, ""
	cfg.Auth.GatewaySecrets = []string{base64.RawURLEncoding.EncodeToString(make([]byte, 32))}
	cfg.Ward.Events = WardEvents{Disabled: true}
	cfg.Ward.Webhook.AppSecrets = map[string][]string{"app": nil}
	if err := cfg.Validate(); err != nil {
		t.Errorf("everything on: %v", err)
	}
	if cfg.Ward.Webhook.Configured() {
		t.Error("a webhook without secrets is on")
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

func TestRunFails(t *testing.T) {
	secret := hail.NewSecret().Encode()
	path := writeConfig(t, strings.Replace(minimal, "%s", secret, 1)+"nats = { creds_file = \"/nonexistent\" }\n")
	var log bytes.Buffer
	err := Run(context.Background(), []string{"-config", path}, Options{Log: &log, Lookup: noEnv})
	if err == nil || !strings.Contains(err.Error(), "nats") {
		t.Fatalf("Run: %v", err)
	}
	if err := Run(context.Background(), []string{"-config", "/nonexistent"}, Options{Log: &log, Lookup: noEnv}); err == nil {
		t.Fatal("Run without a configuration")
	}
}

func TestGatewayVerificationStatus(t *testing.T) {
	var buf bytes.Buffer
	s := Service{logger: slog.New(slog.NewTextHandler(&buf, nil))}
	for _, on := range []bool{false, true} {
		s.verifiesGateway = on
		s.warnUnsigned()
		w := httptest.NewRecorder()
		s.status(w, nil)
		var b map[string]bool
		if json.Unmarshal(w.Body.Bytes(), &b) != nil || len(b) != 1 || b["identity_verification"] != on || strings.Contains(buf.String(), "identity verification disabled") == on {
			t.Fatal(w.Body, buf.String())
		}
		buf.Reset()
	}
}
