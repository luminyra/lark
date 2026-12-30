//go:build integration

// Package e2e runs lark against PostgreSQL and an embedded NATS server, as
// pier and ward would use it: clients send commands over NATS request and
// reply with pier's headers, receive frames from an in-process moor node,
// and call the HTTP API with ward's tokens.
package e2e

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luminyra/beam"
	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/codec/toml"
	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/errs"
	"github.com/luminyra/hail"
	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/lark/internal/adapter/delivery"
	"github.com/luminyra/lark/internal/adapter/storage/storagetest"
	"github.com/luminyra/lark/internal/adapter/ward/wardtest"
	"github.com/luminyra/lark/internal/lark"
	"github.com/luminyra/moor"
	moornats "github.com/luminyra/moor/nats"
	pier "github.com/luminyra/pier/api"
	"github.com/luminyra/seal"
	"github.com/luminyra/seal/pass"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/seal/workload"
	wardevent "github.com/luminyra/ward/event"
	"github.com/nats-io/nats-server/v2/server"
	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

const (
	issuer = "https://ward.test"
	appID  = "app-1"
	// commandBackground is pier's own SetBackground command.
	commandBackground = 1
)

type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// startNATS runs a NATS server with JetStream for the test.
func startNATS(t testing.TB) string {
	t.Helper()
	s, err := server.NewServer(&server.Options{
		Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: t.TempDir(), NoLog: true, NoSigs: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	go s.Start()
	if !s.ReadyForConnections(10 * time.Second) {
		t.Fatal("NATS did not start")
	}
	t.Cleanup(func() { s.Shutdown(); s.WaitForShutdown() })
	return s.ClientURL()
}

// ward signs access tokens and serves their keys over HTTP, and serves the
// users' push tokens over gRPC, recording the tokens lark unregisters.
type ward struct {
	t      testing.TB
	signer *seal.Signer
	server *httptest.Server
	grpc   *wardtest.Server
	down   atomic.Bool // answers nothing about apps.
	gone   atomic.Bool // has the app appID no longer.
}

// apps are the names of ward's apps, by ID. sk_<app> is a secret key of each.
var apps = map[string]string{appID: "Chat", "app-2": "", "app-3": "Third", consoleApp: "Console", keptApp: "Kept"}

// serveApps serves what lark asks about apps over HTTP: their names, and whether
// a secret key is one of an app's.
func (w *ward) serveApps(mux *http.ServeMux) {
	mux.HandleFunc("GET /oauth2/apps", func(rw http.ResponseWriter, r *http.Request) {
		if w.down.Load() {
			http.Error(rw, "down", http.StatusBadGateway)
			return
		}
		found := []map[string]string{}
		for _, id := range r.URL.Query()["app_id"] {
			if name, ok := apps[id]; ok && (id != appID || !w.gone.Load()) {
				found = append(found, map[string]string{"app_id": id, "name": name, "icon_url": "https://ward.test/" + id + "/128.png"})
			}
		}
		_ = json.NewEncoder(rw).Encode(map[string]any{"apps": found})
	})
	mux.HandleFunc("POST /oauth2/revoke", func(rw http.ResponseWriter, r *http.Request) {
		if app := r.PostFormValue("client_id"); r.PostFormValue("client_secret") != "sk_"+app {
			rw.WriteHeader(http.StatusUnauthorized)
			_, _ = rw.Write([]byte(`{"error":"invalid_client"}`))
		}
	})
}

const secretKey = "sk_test"

// startWard serves plain text, or with id the mutual TLS of ward's identity.
func startWard(t testing.TB, id *workload.Identity) *ward {
	t.Helper()
	key, err := seal.GenerateKey("EdDSA")
	if err != nil {
		t.Fatal(err)
	}
	ring, err := seal.NewKeyRing(key)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := seal.NewSigner(seal.SignerConfig{Issuer: issuer, Keys: ring, Type: "at+jwt"})
	if err != nil {
		t.Fatal(err)
	}
	var opts []grpc.ServerOption
	if id != nil {
		opts = append(opts, grpc.Creds(credentials.NewTLS(id.ServerTLS())))
	}
	w := &ward{t: t, signer: signer, grpc: wardtest.Start(t, map[string]string{secretKey: appID, "sk_app-3": "app-3"}, opts...)}
	mux := http.NewServeMux()
	mux.Handle("GET /.well-known/jwks.json", ring.Handler(time.Minute))
	w.serveApps(mux)
	w.server = httptest.NewUnstartedServer(mux)
	if id != nil {
		w.server.TLS = id.ServerTLS()
		w.server.StartTLS()
	} else {
		w.server.Start()
	}
	t.Cleanup(w.server.Close)
	return w
}

func (w *ward) setTargets(user string, targets ...wardtest.Target) {
	w.grpc.Set(appID, user, targets...)
}

// unregisteredTokens returns the tokens unregistered, as "<provider>:<token>".
func (w *ward) unregisteredTokens() []string {
	var out []string
	for _, u := range w.grpc.Unregistered() {
		out = append(out, strings.TrimPrefix(u, appID+"/"))
	}
	return out
}

func target(session, provider, token, environment string) wardtest.Target {
	return wardtest.Target{SessionID: session, Provider: provider, Token: token, Environment: environment}
}

// token is an access token of user's session sid.
func (w *ward) token(user, sid string) string {
	w.t.Helper()
	tok, err := w.signer.Sign(context.Background(), seal.Token{
		Subject: user, Audience: []string{appID}, TTL: time.Hour,
		Extra: map[string]any{"sid": sid, "device_id": "dev-" + sid, "platform": "ios"},
	})
	if err != nil {
		w.t.Fatal(err)
	}
	return tok
}

// pusher stands for the push services: it records what it is asked to
// send, and answers each token as statuses says, Sent by default.
type pusher struct {
	mu       sync.Mutex
	sent     []sent
	statuses map[string][]beam.Status
	notify   chan sent
}

type sent struct {
	Provider, Token string
	Notification    beam.Notification
}

func newPusher() *pusher {
	return &pusher{statuses: map[string][]beam.Status{}, notify: make(chan sent, 100)}
}

func (p *pusher) Send(_ context.Context, n beam.Notification, targets ...beam.Target) beam.Results {
	p.mu.Lock()
	defer p.mu.Unlock()
	results := make(beam.Results, len(targets))
	for i, t := range targets {
		status := beam.Sent
		if list := p.statuses[t.Token]; len(list) > 0 {
			status, p.statuses[t.Token] = list[0], list[1:]
		}
		results[i] = beam.Result{Target: t, Status: status}
		if status != beam.Sent {
			results[i].Err = errors.New(status.String())
		}
		s := sent{Provider: t.Provider, Token: t.Token, Notification: n}
		p.sent = append(p.sent, s)
		p.notify <- s
	}
	return results
}

// senders are the push services of apps, by ID.
type senders map[string]delivery.Sender

func (s senders) Sender(app string) (delivery.Sender, error) { return s[app], nil }

// next waits for the next send.
func (p *pusher) next(t testing.TB) sent {
	t.Helper()
	select {
	case s := <-p.notify:
		return s
	case <-time.After(5 * time.Second):
		t.Fatal("no push notification")
		return sent{}
	}
}

// none checks that nothing is sent for a while.
func (p *pusher) none(t testing.TB, wait time.Duration) {
	t.Helper()
	select {
	case s := <-p.notify:
		t.Fatalf("unexpected push notification to %s: %+v", s.Token, s.Notification)
	case <-time.After(wait):
	}
}

// env is a running lark with its dependencies.
type env struct {
	t        testing.TB
	ward     *ward
	push     *pusher
	nc       *natsgo.Conn
	exchange *dovenats.Exchange
	node     *moor.Server
	addrs    map[string]net.Addr
	secret   hail.Secret
	gateway  *pass.Signer
	// viaGateway makes api calls as quay forwards them.
	viaGateway bool
	js         jetstream.JetStream
	db         *sql.DB
	log        *logBuffer
	words      string
	config     string // the path of the configuration
	bucket     *storagetest.Bucket
	// realPush sends with the push services of the settings, and not to push.
	realPush bool
	// adminKeys are the admin keys of app-1 and app-2, by app.
	adminKeys map[string]string
	// as is the service whose certificate admin and api call with, nil for
	// plain text.
	as *workload.Identity
	// sweep is the AppSweep of what run starts.
	sweep time.Duration
}

// settings change the configuration of a test's lark.
type settings struct {
	fullPushLimit int
	filterMode    string
	onDelete      string
	sendRate      int
	// extra is TOML tables appended to the configuration, such as an events
	// section. {ward} stands for the URL of ward's keys.
	extra string
	// limits is TOML lines appended to the limits table.
	limits string
	// app is TOML keys added to app-1's table, such as its policies.
	app string
	// maxMembers is groups.max_members, 6 when 0.
	maxMembers int
	// messages and users are TOML keys added to those tables.
	messages, users string
	// deliveryInterval is delivery.interval, 1m when empty.
	deliveryInterval string
	// way, when set, is how lark reaches NATS. It may be cut.
	way *relay
	// realPush sends with the push services of the settings, and pushNetworks
	// is push.allow_networks.
	realPush     bool
	pushNetworks string
	// ward is ward's identity, with which it then serves mutual TLS.
	ward *workload.Identity
}

func start(t testing.TB, s settings) *env {
	t.Helper()
	if s.fullPushLimit == 0 {
		s.fullPushLimit = 200
	}
	if s.filterMode == "" {
		s.filterMode = "mask"
	}
	if s.onDelete == "" {
		s.onDelete = "remove"
	}
	if s.sendRate == 0 {
		s.sendRate = 1000
	}
	if s.maxMembers == 0 {
		s.maxMembers = 6
	}
	natsURL := startNATS(t)
	gatewaySecret := []byte(strings.Repeat("g", 32))
	gateway, err := pass.NewSigner(pass.SignerConfig{Secret: gatewaySecret})
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, ward: startWard(t, s.ward), push: newPusher(), secret: hail.NewSecret(), gateway: gateway, log: &logBuffer{}, realPush: s.realPush, bucket: storagetest.New(t)}
	nc, err := natsgo.Connect(natsURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	e.nc = nc
	if e.js, err = jetstream.New(nc); err != nil {
		t.Fatal(err)
	}
	// ward's stream, as ward creates it.
	if _, err := e.js.CreateStream(t.Context(), jetstream.StreamConfig{Name: "WARD_EVENTS", Subjects: []string{"ward.events.>"}}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	e.words = filepath.Join(dir, "words.txt")
	if err := os.WriteFile(e.words, []byte("darn\nheck\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.adminKeys = map[string]string{}
	records := map[string]string{}
	for _, app := range []string{appID, "app-2"} {
		key, record, err := seal.GenerateAPIKey("lark")
		if err != nil {
			t.Fatal(err)
		}
		e.adminKeys[app] = key
		records[app] = fmt.Sprintf(`admin_keys = [{ name = "backend", id = %q, hash = "%x" }]`, record.ID, record.Hash)
	}
	larkNATS := natsURL
	if s.way != nil {
		s.way.to = strings.TrimPrefix(natsURL, "nats://")
		larkNATS = "nats://" + s.way.addr
	}
	databaseURL := casktest.URL(t, "LARK_TEST_DATABASE_URL")
	if e.db, err = sql.Open("pgx", databaseURL); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.db.Close() })
	old := fmt.Sprintf(`
[[apps]]
id = "%[1]s"
secret_key = "%[2]s"
%[15]s
%[16]s

[[apps]]
id = "app-2"
%[17]s

[auth]
issuer = "%[4]s"
jwks_url = "%[5]s/.well-known/jwks.json"
gateway_secrets = ["%[13]s"]

[ward]
address = "%[14]s"
insecure = %[22]t
targets_ttl = "1h"

[ward.webhook]
secrets = ["%[3]s"]

[database]
url = "%[6]s"

[nats]
url = "%[7]s"

[http]
addr = "127.0.0.1:0"

[grpc]
addr = "127.0.0.1:0"

[internal]
addr = "127.0.0.1:0"

# The relays are woken on commit; their polls only pick up retries and
# what other replicas staged, so a frame that waited for one would fail
# the tests.
[delivery]
full_push_limit = %[8]d
interval = "%[23]s"

[push]
interval = "500ms"
allow_networks = [%[24]s]

[groups]
max_members = %[18]d
read_receipts = true

[messages]
recall_window = "1h"
edit_window = "1h"
%[19]s

[filter]
mode = "%[9]s"
words = ["%[10]s"]
reload = "50ms"

[limits]
send_rate = %[11]d
send_window = "1s"
%[21]s

[storage]
endpoint = "%[25]s"
bucket = "lark"
access_key_id = "test"
secret_access_key = "test-secret"

[users]
on_delete = "%[12]s"
%[20]s

[log]
level = "debug"

[lifecycle]
shutdown_timeout = "10s"
`, appID, secretKey, e.secret.Encode(), issuer, e.ward.server.URL, databaseURL, larkNATS, s.fullPushLimit, s.filterMode, e.words, s.sendRate, s.onDelete,
		base64.StdEncoding.EncodeToString(gatewaySecret), e.ward.grpc.Addr, records[appID], s.app, records["app-2"], s.maxMembers, s.messages, s.users, s.limits, s.ward == nil, cmp.Or(s.deliveryInterval, "1m"), s.pushNetworks, e.bucket.URL) + strings.ReplaceAll(s.extra, "{ward}", e.ward.server.URL)
	// The apps go into the database as an operator with a lark from before
	// would move them, and the rest is its configuration.
	path := filepath.Join(dir, "old.toml")
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	e.config = filepath.Join(dir, "lark.toml")
	if err := os.WriteFile(e.config, withoutApps(t, old), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := lark.Import(t.Context(), []string{path, "-yes", "-config", e.config}, e.options(), io.Discard); err != nil {
		t.Fatal(err)
	}
	e.addrs = e.run()

	// Wait for the shared user, machine and session consumers before publishing.
	if s.way == nil {
		eventually(t, "ward's events consumed", e.hearsWard)
	}
	if e.exchange, err = dovenats.NewExchange(dovenats.ExchangeConfig{Conn: nc, Prefix: "im.rpc"}); err != nil {
		t.Fatal(err)
	}
	e.startNode()
	return e
}

// withoutApps returns an old configuration as it is once its apps have moved to
// the database, with a key for their secrets.
func withoutApps(t testing.TB, old string) []byte {
	t.Helper()
	var all map[string]any
	if err := toml.Unmarshal([]byte(old), &all); err != nil {
		t.Fatal(err)
	}
	for _, moved := range []string{"apps", "reactions", "reports", "filter"} {
		delete(all, moved)
	}
	for section, names := range map[string][]string{
		"groups":   {"max_members", "members_can_add", "members_can_mention_all", "read_receipts"},
		"messages": {"recall_window", "edit_window", "moderators_recall", "strict_mentions"}, "push": {"hide_previews"},
	} {
		if table, ok := all[section].(map[string]any); ok {
			for _, name := range names {
				delete(table, name)
			}
		}
	}
	all["secrets"] = map[string]any{"key": safe.GenerateKey()}
	config, err := toml.Marshal(all)
	if err != nil {
		t.Fatal(err)
	}
	return config
}

// upload sends body to where up says.
func (e *env) upload(up *chatv1.CreateUploadResponse, contentType, body string) {
	e.t.Helper()
	req, err := http.NewRequestWithContext(e.t.Context(), up.GetMethod(), up.GetUrl(), strings.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		e.t.Fatalf("upload: %s", resp.Status)
	}
}

func (e *env) options() lark.Options {
	return lark.Options{
		Version: "test", Log: e.log,
		Lookup: func(string) (string, bool) { return "", false },
	}
}

// run serves e.config until the test ends, and returns where.
func (e *env) run() map[string]net.Addr {
	t := e.t
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan map[string]net.Addr, 1)
	done := make(chan error, 1)
	o := e.options()
	o.Started, o.AppSweep = func(a map[string]net.Addr) { started <- a }, e.sweep
	if !e.realPush {
		o.Senders = senders{appID: e.push}
	}
	go func() { done <- lark.Run(ctx, []string{"-config", e.config}, o) }()
	var addrs map[string]net.Addr
	select {
	case addrs = <-started:
	case err := <-done:
		cancel()
		t.Fatalf("lark did not start: %v\n%s", err, e.log)
	case <-time.After(30 * time.Second):
		cancel()
		t.Fatalf("lark did not start in time\n%s", e.log)
	}
	t.Cleanup(func() {
		// The client may have dialed a connection that no request took. The
		// server waits for one, longer than its part of the shutdown.
		http.DefaultClient.CloseIdleConnections()
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("lark stopped with %v", err)
			}
		case <-time.After(30 * time.Second):
			t.Error("lark did not stop")
		}
		if t.Failed() {
			t.Log(e.log)
		}
	})
	return addrs
}

// hearsWard reports whether lark consumes ward's user, machine, session and app
// events, and what ended for itself.
func (e *env) hearsWard() bool {
	stream, err := e.js.Stream(e.t.Context(), "WARD_EVENTS")
	if err != nil {
		return false
	}
	n := 0
	for range stream.ConsumerNames(e.t.Context()).Name() {
		n++
	}
	return n == 5
}

// startNode runs a moor node, as pier would, that clients connect to with
// "app|user|session" as their credentials, keyed by app and user as pier
// keys them.
func (e *env) startNode() {
	t := e.t
	js, err := jetstream.New(e.nc)
	if err != nil {
		t.Fatal(err)
	}
	locator, err := moornats.NewLocator(t.Context(), moornats.Config{JetStream: js})
	if err != nil {
		t.Fatal(err)
	}
	direct, err := dovenats.NewDirect(dovenats.DirectConfig{Conn: e.nc, Prefix: "im.push"})
	if err != nil {
		t.Fatal(err)
	}
	e.node = &moor.Server{
		ListenTCP: "127.0.0.1:0", Node: "node-a", Locator: locator, Broker: direct, RouteTTL: time.Minute,
		Auth: moor.AuthFunc(func(_ context.Context, h moor.Handshake) (moor.Identity, error) {
			app, rest, _ := strings.Cut(string(h.Credentials), "|")
			user, session, _ := strings.Cut(rest, "|")
			return moor.Identity{User: app + ":" + user, Session: session, Device: "dev-" + session, Platform: "ios"}, nil
		}),
		Handler: func(ctx context.Context, req *moor.Request) error {
			if req.Command == commandBackground {
				if err := req.Conn.SetBackground(ctx, len(req.Payload) == 1 && req.Payload[0] == 1); err != nil {
					return err
				}
				return req.Reply(nil)
			}
			return errors.New("unknown command")
		},
	}
	if err := e.node.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = e.node.Shutdown(ctx)
	})
}

// client is a device connected to the moor node.
type client struct {
	t      testing.TB
	user   string
	sid    string
	conn   net.Conn
	reader *bufio.Reader
	frames chan moor.Frame
}

// connect connects a device of user of the app that lark serves.
func (e *env) connect(user, sid string) *client { return e.connectApp(appID, user, sid) }

// connectApp connects a device of user of app.
func (e *env) connectApp(app, user, sid string) *client {
	t := e.t
	t.Helper()
	dialer := net.Dialer{Timeout: 5 * time.Second}
	conn, err := dialer.DialContext(t.Context(), "tcp", e.node.TCPAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	c := &client{t: t, user: user, sid: sid, conn: conn, reader: bufio.NewReader(conn), frames: make(chan moor.Frame, 256)}
	t.Cleanup(func() { _ = conn.Close() })
	c.send(moor.Frame{Kind: moor.KindAuth, ID: 1, Payload: []byte(app + "|" + user + "|" + sid)})
	f, err := moor.ReadFrame(c.reader, 1<<20)
	if err != nil || f.Kind != moor.KindAuthOK {
		t.Fatalf("auth: %+v, %v", f, err)
	}
	go func() {
		defer close(c.frames)
		for {
			f, err := moor.ReadFrame(c.reader, 1<<20)
			if err != nil {
				return
			}
			c.frames <- f
		}
	}()
	// The route is registered once the node acknowledges the connection.
	e.waitRoute(app+":"+user, sid)
	return c
}

// waitRoute waits for the route of a connection of the moor user key,
// app:user.
func (e *env) waitRoute(key, sid string) {
	e.t.Helper()
	js, _ := jetstream.New(e.nc)
	locator, err := moornats.NewLocator(e.t.Context(), moornats.Config{JetStream: js})
	if err != nil {
		e.t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		routes, _ := locator.Lookup(e.t.Context(), key)
		for _, r := range routes {
			if r.Session == sid {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.t.Fatalf("no route for %s/%s", key, sid)
}

func (c *client) send(f moor.Frame) {
	c.t.Helper()
	_ = c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.conn.Write(moor.AppendFrame(nil, f)); err != nil {
		c.t.Fatal(err)
	}
}

// background tells the node that the app went to the background, or came
// back.
func (c *client) background(on bool) {
	c.t.Helper()
	b := byte(0)
	if on {
		b = 1
	}
	c.send(moor.Frame{Kind: moor.KindRequest, Command: commandBackground, ID: 7, Payload: []byte{b}})
	c.expect(func(f moor.Frame) bool { return f.Kind == moor.KindResponse && f.ID == 7 })
}

// expect waits for a frame that matches.
func (c *client) expect(match func(moor.Frame) bool) moor.Frame {
	c.t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case f, ok := <-c.frames:
			if !ok {
				c.t.Fatalf("%s/%s: connection closed", c.user, c.sid)
			}
			if match(f) {
				return f
			}
		case <-timeout:
			c.t.Fatalf("%s/%s: no matching frame", c.user, c.sid)
		}
	}
}

// push waits for a push frame of command and decodes it.
func push[T proto.Message](c *client, command chatv1.Command, out T) T {
	c.t.Helper()
	f := c.expect(func(f moor.Frame) bool { return f.Kind == moor.KindPush && f.Command == uint32(command) })
	if err := proto.Unmarshal(f.Payload, out); err != nil {
		c.t.Fatal(err)
	}
	return out
}

// quiet checks that no push frame of command arrives for a while.
func (c *client) quiet(command chatv1.Command, wait time.Duration) {
	c.t.Helper()
	timeout := time.After(wait)
	for {
		select {
		case f := <-c.frames:
			if f.Kind == moor.KindPush && f.Command == uint32(command) {
				c.t.Fatalf("%s/%s: unexpected frame %d", c.user, c.sid, f.Command)
			}
		case <-timeout:
			return
		}
	}
}

// call sends a command as pier forwards it, for user's session sid.
func (e *env) call(user, sid string, command chatv1.Command, in, out proto.Message) error {
	e.t.Helper()
	payload, err := proto.Marshal(in)
	if err != nil {
		e.t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	headers := map[string]string{}
	pier.Request{Command: uint32(command), ID: "r1", Node: "node-a", Transport: "tcp"}.Write(headers)
	if err := e.gateway.Write(pass.MapCarrier(headers), pass.Identity{
		Issuer: issuer, Subject: user, App: appID, Session: sid, Device: "dev-" + sid, Platform: "ios", AuthMethod: "jwt",
	}); err != nil {
		e.t.Fatal(err)
	}
	reply, err := e.exchange.Request(ctx, dove.Message{Topic: "chat", Payload: payload, Headers: headers})
	if err != nil {
		return err
	}
	if out != nil {
		if err := proto.Unmarshal(reply.Payload, out); err != nil {
			e.t.Fatal(err)
		}
	}
	return nil
}

// admin returns AdminService over gRPC, called with the admin key of app,
// or with authorization as it is when app is "".
func (e *env) admin(app, authorization string) (chatv1.AdminServiceClient, context.Context) {
	e.t.Helper()
	creds := insecure.NewCredentials()
	if e.as != nil {
		creds = credentials.NewTLS(e.as.ClientTLS("lark"))
	}
	conn, err := grpc.NewClient(e.addrs["grpc"].String(), grpc.WithTransportCredentials(creds))
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = conn.Close() })
	if app != "" {
		authorization = "Bearer " + e.adminKeys[app]
	}
	ctx := e.t.Context()
	if authorization != "" {
		ctx = metadata.AppendToOutgoingContext(ctx, "authorization", authorization)
	}
	return chatv1.NewAdminServiceClient(conn), ctx
}

// must is call that fails the test on an error.
func (e *env) must(user, sid string, command chatv1.Command, in, out proto.Message) {
	e.t.Helper()
	if err := e.call(user, sid, command, in, out); err != nil {
		e.t.Fatalf("%v: %v", command, err)
	}
}

// code returns the errs code of err.
func code(err error) string {
	c, _ := errs.Code.Outer(err)
	return c
}

// send sends a text from user's session sid.
func (e *env) send(user, sid string, conversation int64, clientID, text string) *chatv1.Message {
	e.t.Helper()
	var out chatv1.SendMessageResponse
	e.must(user, sid, chatv1.Command_COMMAND_SEND_MESSAGE, &chatv1.SendMessageRequest{
		ConversationId: conversation, ClientMsgId: clientID, Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: text,
	}, &out)
	return out.GetMessage()
}

// api calls the HTTP API with user's token and decodes the answer into
// out, which may be nil, and returns the status.
func (e *env) api(user, method, path string, in proto.Message, out proto.Message) (int, map[string]any) {
	e.t.Helper()
	var body io.Reader
	if in != nil {
		b, err := protojson.Marshal(in)
		if err != nil {
			e.t.Fatal(err)
		}
		body = bytes.NewReader(b)
	}
	scheme := "http://"
	if e.as != nil {
		scheme = "https://"
	}
	req, err := http.NewRequestWithContext(e.t.Context(), method, scheme+e.addrs["http"].String()+path, body)
	if err != nil {
		e.t.Fatal(err)
	}
	switch {
	case user != "" && e.viaGateway:
		// As quay sends it: the identity it verified, signed, and no token.
		if err := e.gateway.Write(pass.HeaderCarrier(req.Header), pass.Identity{
			Issuer: issuer, Subject: user, App: appID, Session: "web-" + user, Device: "web-" + user, AuthMethod: "jwt",
		}); err != nil {
			e.t.Fatal(err)
		}
	case user != "":
		req.Header.Set("Authorization", "Bearer "+e.ward.token(user, "web-"+user))
	}
	req.Header.Set("Content-Type", "application/json")
	client := e.as.HTTPClient("lark")
	if e.as != nil {
		defer client.CloseIdleConnections()
	}
	resp, err := client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := resp.Body.Close(); err != nil {
		e.t.Fatal(err)
	}
	if resp.StatusCode/100 != 2 {
		var problem map[string]any
		_ = json.Unmarshal(data, &problem)
		return resp.StatusCode, problem
	}
	if out != nil {
		if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(data, out); err != nil {
			e.t.Fatalf("%s %s: %v: %s", method, path, err, data)
		}
	}
	return resp.StatusCode, nil
}

// group creates a group of owner with the members over HTTP.
func (e *env) group(owner string, members ...string) *chatv1.Conversation {
	e.t.Helper()
	var c chatv1.Conversation
	if status, problem := e.api(owner, http.MethodPost, "/v1/conversations:group", &chatv1.CreateGroupRequest{Name: "Team", MemberIds: members}, &c); status != http.StatusOK {
		e.t.Fatalf("create group: %d %v", status, problem)
	}
	return &c
}

// webhook posts a signed ward webhook and returns the status.
func (e *env) webhook(kind string, data map[string]any) int {
	e.t.Helper()
	data["appId"] = appID
	body, err := json.Marshal(map[string]any{"type": kind, "timestamp": time.Now().UTC().Format(time.RFC3339), "data": data})
	if err != nil {
		e.t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(e.t.Context(), http.MethodPost, "http://"+e.addrs["internal"].String()+"/hooks/ward", bytes.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	hail.SetHeaders(req.Header, "msg_"+strconv.FormatInt(time.Now().UnixNano(), 10), time.Now(), body, e.secret)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := resp.Body.Close(); err != nil {
		e.t.Fatal(err)
	}
	return resp.StatusCode
}

// event publishes one of ward's events to NATS, as ward does.
func (e *env) event(kind string, data map[string]any) {
	e.t.Helper()
	data["appId"] = appID
	body, err := json.Marshal(map[string]any{"type": kind, "timestamp": time.Now().UTC().Format(time.RFC3339), "data": data})
	if err != nil {
		e.t.Fatal(err)
	}
	id := "evt_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := dovenats.NewPublisher(e.js).Publish(e.t.Context(), dove.Message{
		ID: id, Topic: wardevent.Subject("", appID, wardevent.Type(kind)), Payload: body,
		Headers: map[string]string{"Ward-Event-Type": kind, "Ward-App-Id": appID},
	}); err != nil {
		e.t.Fatal(err)
	}
}

// eventually retries check until it passes or five seconds pass.
func eventually(t testing.TB, what string, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !check() {
		if time.Now().After(deadline) {
			t.Fatalf("%s: timed out", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// message waits for a MessagePush of seq.
func (c *client) message(seq int64) *chatv1.MessagePush {
	c.t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case f, ok := <-c.frames:
			if !ok {
				c.t.Fatalf("%s/%s: connection closed", c.user, c.sid)
			}
			if f.Kind != moor.KindPush || f.Command != uint32(chatv1.Command_COMMAND_MESSAGE_PUSH) {
				continue
			}
			var p chatv1.MessagePush
			if err := proto.Unmarshal(f.Payload, &p); err != nil {
				c.t.Fatal(err)
			}
			if p.GetMessage().GetSeq() == seq {
				return &p
			}
		case <-timeout:
			c.t.Fatalf("%s/%s: no message %d", c.user, c.sid, seq)
		}
	}
}

type moorFrame = moor.Frame

const pushKind = moor.KindPush

// isMessage reports whether f is a MessagePush of a system event.
func isMessage(f moor.Frame, event chatv1.SystemEventType) bool {
	if f.Kind != moor.KindPush || f.Command != uint32(chatv1.Command_COMMAND_MESSAGE_PUSH) {
		return false
	}
	var p chatv1.MessagePush
	return proto.Unmarshal(f.Payload, &p) == nil && p.GetMessage().GetSystem().GetType() == event
}

func decodeNotice(t testing.TB, f moor.Frame) *chatv1.ConversationNotice {
	t.Helper()
	var n chatv1.ConversationNotice
	if err := proto.Unmarshal(f.Payload, &n); err != nil {
		t.Fatal(err)
	}
	return &n
}
