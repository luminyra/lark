package lark

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/luminyra/beam"
	"github.com/luminyra/beam/apns"
	"github.com/luminyra/beam/fcm"
	"github.com/luminyra/beam/wns"
	"github.com/luminyra/cask"
	"github.com/luminyra/comb"
	"github.com/luminyra/conf"
	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/dove/outbox"
	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/lark/internal/adapter/delivery"
	"github.com/luminyra/lark/internal/adapter/filter"
	"github.com/luminyra/lark/internal/adapter/idgen"
	"github.com/luminyra/lark/internal/adapter/meter"
	"github.com/luminyra/lark/internal/adapter/persistence"
	"github.com/luminyra/lark/internal/adapter/persistence/migrations"
	"github.com/luminyra/lark/internal/adapter/storage"
	"github.com/luminyra/lark/internal/adapter/ward"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/lark/internal/port/rpc"
	"github.com/luminyra/lark/internal/port/socket"
	"github.com/luminyra/lark/internal/port/webhook"
	"github.com/luminyra/moor"
	moornats "github.com/luminyra/moor/nats"
	"github.com/luminyra/obs/otelcask"
	"github.com/luminyra/obs/oteldove"
	"github.com/luminyra/obs/otelmemo"
	"github.com/luminyra/obs/otelresil"
	"github.com/luminyra/obs/oteltrans"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/ordo"
	"github.com/luminyra/resil"
	resilnats "github.com/luminyra/resil/nats"
	"github.com/luminyra/seal"
	"github.com/luminyra/silo"
	"github.com/luminyra/sl"
	"github.com/luminyra/srv"
	"github.com/luminyra/trans/rest"
	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	_ "github.com/jackc/pgx/v5/stdlib" // registers pgx
)

// Options are the parts of Run that a test or a main function chooses.
type Options struct {
	// Version is reported in telemetry.
	Version string
	// Log receives the log; nil means standard error.
	Log io.Writer
	// Lookup reads the environment; nil means os.LookupEnv.
	Lookup func(string) (string, bool)
	// Started, when set, is called once every listener accepts, with the
	// bound address of each: "http", "grpc" and "internal".
	Started func(map[string]net.Addr)
	// Senders, when set, replace the push providers of the apps, by app
	// ID, such as fakes in tests.
	Senders map[string]delivery.Sender
	// HTTPClient, when set, calls ward.
	HTTPClient *http.Client
}

const readHeaderTimeout, idleTimeout = 10 * time.Second, 2 * time.Minute

// Load reads and validates the configuration.
func Load(args []string, lookup func(string) (string, bool), out io.Writer) (Config, error) {
	program := Program(lookup)
	program.Output = out
	cfg, err := program.Load[Config](args)
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		return cfg, srv.UsageError(err)
	}
	return cfg, err
}

// Run serves until ctx ends. args are the command-line arguments.
func Run(ctx context.Context, args []string, o Options) error {
	out := o.Log
	if out == nil {
		out = os.Stderr
	}
	cfg, err := Load(args, o.Lookup, out)
	if err != nil {
		return err
	}
	logger := sl.New(out, cfg.Log, telemetry.LogMiddleware())
	slog.SetDefault(logger)

	tc := cfg.Telemetry
	tc.Prometheus = tc.Prometheus || !cfg.Internal.Disabled
	ins, err := telemetry.Setup(ctx, tc, telemetry.WithService("lark", o.Version), telemetry.WithErrorLogger(logger))
	if err != nil {
		return fmt.Errorf("telemetry: %w", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := ins.Shutdown(ctx); err != nil {
			logger.Warn("telemetry not flushed", slog.Any("error", err))
		}
	}()
	// With telemetry.otlp_logs, records also go to the collector. The
	// error logger above stays as it was, so failed exports are not exported.
	logger = slog.New(ins.LogHandler(logger.Handler()))
	slog.SetDefault(logger)
	metrics := meter.New(ins.MeterProvider())

	db, err := cask.Open("pgx", cfg.Database, cask.Config{Dialect: cask.Postgres, Hook: otelcask.Hook(ins)})
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer db.Close()

	nc, err := connect(cfg.NATS, logger)
	if err != nil {
		return fmt.Errorf("nats: %w", err)
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		return fmt.Errorf("nats: %w", err)
	}

	p := &process{cfg: cfg, logger: logger, ins: ins, metrics: metrics, resil: otelresil.New(ins), db: db, nc: nc, js: js, options: o}
	return p.run(ctx)
}

// process holds what Run assembles.
type process struct {
	cfg     Config
	logger  *slog.Logger
	ins     *telemetry.Instruments
	metrics *meter.Metrics
	resil   *otelresil.Metrics
	db      *cask.DB
	nc      *natsgo.Conn
	js      jetstream.JetStream
	options Options
}

func (p *process) run(ctx context.Context) error {
	cfg, logger, db := p.cfg, p.logger, p.db
	apps := cfg.AppIDs()

	locator, err := moornats.NewLocator(ctx, moornats.Config{JetStream: p.js, Bucket: cfg.NATS.RoutesBucket})
	if err != nil {
		return fmt.Errorf("routes: %w", err)
	}
	direct, err := dovenats.NewDirect(dovenats.DirectConfig{Conn: p.nc, Prefix: cfg.NATS.PushPrefix})
	if err != nil {
		return fmt.Errorf("push: %w", err)
	}
	defer direct.Close()
	router := &moor.Router{Locator: locator, Publisher: direct}
	exchange, err := dovenats.NewExchange(dovenats.ExchangeConfig{Conn: p.nc, Prefix: cfg.NATS.RPCPrefix})
	if err != nil {
		return fmt.Errorf("rpc: %w", err)
	}
	defer exchange.Close()

	frames, err := outbox.New(db.Pool(), outbox.Config{Table: "lark_delivery", Dialect: outbox.Postgres})
	if err != nil {
		return err
	}
	pushes, err := outbox.New(db.Pool(), outbox.Config{Table: "lark_push", Dialect: outbox.Postgres})
	if err != nil {
		return err
	}
	targets, client, err := p.pushTargets()
	if err != nil {
		return err
	}
	defer targets.Close()
	senders, err := p.senders()
	if err != nil {
		return err
	}

	store := persistence.New(db)
	ids := &lazyIDs{}
	options := chats.Options{
		Store: store, IDs: ids,
		Events:       delivery.Events{Frames: frames.TxPublisher(db.TxOf), AfterCommit: db.AfterCommit, Wake: frames.Wake},
		Typing:       delivery.Typing{Router: router, Metrics: p.metrics},
		PushTargets:  targets,
		Limits:       chat.Limits{MaxTextBytes: cfg.Messages.MaxTextBytes, MaxCustomBytes: cfg.Messages.MaxCustomBytes},
		Groups:       chat.GroupRules{MaxMembers: cfg.Groups.MaxMembers, MembersCanAdd: cfg.Groups.MembersCanAdd},
		RecallWindow: cfg.Messages.RecallWindow, EditWindow: cfg.Messages.EditWindow,
		ModeratorsRecall: cfg.Messages.ModeratorsRecall, GroupReceipts: cfg.Groups.ReadReceipts,
		LargeGroup: cfg.Delivery.FullPushLimit, HidePreviews: cfg.Push.HidePreviews,
		AnonymizeDeleted: cfg.Users.OnDelete == "anonymize",
		SyncMargin:       cfg.Sync.Margin, SyncRetention: cfg.Sync.Retention, TypingTTL: cfg.Messages.TypingTTL,
		Uploads: uploadRules(cfg.Uploads), Logger: logger,
	}
	var words *comb.Live
	if cfg.Filter.Mode != filter.Off {
		if words, err = wordLists(cfg.Filter); err != nil {
			return fmt.Errorf("filter: %w", err)
		}
		words.OnError(func(err error) {
			logger.Error("word lists not reloaded; the previous ones stay", slog.Any("error", err))
		})
		options.Filter = filter.Filter{Live: words, Mode: cfg.Filter.Mode}
	}
	if cfg.Limits.SendRate > 0 {
		counters, err := resilnats.NewCounterStore(context.WithoutCancel(ctx), resilnats.CounterConfig{JetStream: p.js, Stream: cfg.Limits.Stream, MaxWindow: cfg.Limits.SendWindow})
		if err != nil {
			return fmt.Errorf("limits: %w", err)
		}
		limiter, err := resil.NewSharedLimiter(counters, "send", p.resil.SharedLimiterConfig("send", resil.SharedLimiterConfig{
			Limit: cfg.Limits.SendRate, Window: cfg.Limits.SendWindow,
			OnStoreError: func(err error) { logger.Warn("send limit store failed", slog.Any("error", err)) },
		}))
		if err != nil {
			return fmt.Errorf("limits: %w", err)
		}
		options.SendLimit = countedLimit{limiter, p.resil}
	}
	if cfg.Storage != nil {
		bucket, err := silo.New(*cfg.Storage)
		if err != nil {
			return fmt.Errorf("storage: %w", err)
		}
		options.Storage = storage.Storage{Client: bucket, UploadTTL: cfg.Uploads.UploadTTL, DownloadTTL: cfg.Uploads.DownloadTTL}
	}
	service, err := chats.New(options)
	if err != nil {
		return err
	}

	// Notifications and their retries are staged in transactions of their
	// own, after which this replica's push relay looks at once.
	pushPublisher := pushes.TxPublisher(db.TxOf)
	stagePush := func(ctx context.Context, msg dove.Message) error {
		return db.Tx(ctx, func(ctx context.Context) error {
			db.AfterCommit(ctx, func(context.Context) { pushes.Wake() })
			return pushPublisher.Publish(ctx, msg)
		})
	}
	frameRelay := frames.Relay(&delivery.Frames{
		Router: router, Locator: locator, Members: store, Stage: stagePush, FullPushLimit: cfg.Delivery.FullPushLimit, Metrics: p.metrics,
	}, outbox.RelayConfig{
		Interval: cfg.Delivery.Interval, BatchSize: cfg.Delivery.BatchSize, Concurrency: cfg.Delivery.Concurrency, Retention: cfg.Delivery.Retention,
		Retry: p.resil.Retry("delivery", resil.Retry{Delay: 100 * time.Millisecond, MaxDelay: 5 * time.Second}), Claimer: frames.Claimer(), Logger: logger,
	})
	pushRelay := pushes.Relay(&delivery.Push{
		Store: store, Targets: targets, Ward: client, Senders: senders, Stage: stagePush,
		HidePreviews: cfg.Push.HidePreviews, Texts: cfg.Push.Texts, TTL: cfg.Push.TTL, MaxAttempts: cfg.Push.MaxAttempts,
		Metrics: p.metrics, Logger: logger,
	}, outbox.RelayConfig{
		Interval: cfg.Push.Interval, BatchSize: cfg.Push.BatchSize, Concurrency: cfg.Push.Concurrency, Retention: cfg.Push.Retention,
		Retry: p.resil.Retry("push", resil.Retry{Delay: time.Second, MaxDelay: time.Minute}), Claimer: pushes.Claimer(), Logger: logger,
	})

	calls, err := exchange.Answer(cfg.NATS.Subject, cfg.NATS.Queue)
	if err != nil {
		return fmt.Errorf("rpc: %w", err)
	}
	responder := dove.NewResponder(calls, (&socket.Handler{Chats: service, Apps: apps, Metrics: p.metrics}).Reply, dove.ResponderConfig{
		Concurrency: cfg.NATS.Concurrency, Middleware: []dove.Middleware{oteldove.ResponderMiddleware(p.ins)}, Logger: logger,
	})

	verifier, err := seal.NewVerifier(seal.VerifierConfig{
		Issuer: cfg.Auth.Issuer, Audience: apps, Algorithms: cfg.Auth.Algorithms,
		Leeway: cfg.Auth.Leeway, Keys: seal.JWKS(cfg.Auth.JWKSURL, cfg.Auth.JWKS),
	})
	if err != nil {
		return srv.UsageError(fmt.Errorf("auth: %w", err))
	}
	secrets, err := cfg.WebhookSecrets()
	if err != nil {
		return srv.UsageError(err)
	}

	life := cfg.Lifecycle
	life.Logger = logger
	lifecycle := srv.New(life)
	lifecycle.Check("postgres", db.Ping)
	lifecycle.Check("nats", func(context.Context) error {
		if !p.nc.IsConnected() {
			return errors.New("not connected to NATS")
		}
		return nil
	})
	server := rest.NewServer(rest.ServerOptions{
		GRPCAddr: cfg.GRPC.Addr, HTTPAddr: cfg.HTTP.Addr, Logger: logger,
		Middleware: rpc.Middleware(verifier, logger),
		Handlers: map[string]http.Handler{
			"POST " + cfg.HTTP.WebhookPath: &webhook.Handler{Users: service, Secrets: secrets, Logger: logger},
		},
		Ready:           lifecycle.ReadyHandler(),
		Instrumentation: oteltrans.Instrumentation(p.ins),
		TrustedProxies:  cfg.HTTP.TrustedProxies,
	})
	if err := chatv1.RegisterChatServiceTrans(server.Gateway(), &rpc.Server{Chats: service, Auth: rpc.Auth{Apps: apps}, Metrics: p.metrics}); err != nil {
		return err
	}

	addrs := map[string]func() net.Addr{"http": server.HTTPAddr, "grpc": server.GRPCAddr}
	if !cfg.Internal.Disabled {
		internal := srv.HTTP(cfg.Internal.Addr, &http.Server{
			Handler: internalHandler(lifecycle, p.ins.PrometheusHandler()), ReadHeaderTimeout: readHeaderTimeout, IdleTimeout: idleTimeout,
		})
		addrs["internal"] = internal.Addr
		// First, so that lark answers /livez while it migrates.
		lifecycle.Add(srv.Serve("internal", internal))
	}
	forget, err := p.nc.Subscribe(cfg.NATS.ForgetSubject, func(msg *natsgo.Msg) {
		if app, user, ok := strings.Cut(string(msg.Data), "\x00"); ok {
			targets.Drop(app, user)
		}
	})
	if err != nil {
		return fmt.Errorf("nats: %w", err)
	}
	defer forget.Unsubscribe()
	targets.Announce = func(app, user string) {
		if err := p.nc.Publish(cfg.NATS.ForgetSubject, []byte(app+"\x00"+user)); err != nil {
			logger.Warn("push token cache not cleared on the other replicas", slog.Any("error", err))
		}
	}

	lifecycle.Add(
		srv.Hook("migrations", func(ctx context.Context) error { return db.Migrate(ctx, migrations.FS) }, nil),
		srv.Hook("ids", func(ctx context.Context) error { return ids.start(ctx, p) }, ids.stop),
		srv.Serve("delivery", frameRelay),
		srv.Serve("push", pushRelay),
		srv.Worker("housekeeping", func(ctx context.Context) error { return housekeep(ctx, service, cfg.Sync.Housekeeping, logger) }),
		srv.Serve("socket", responder),
		srv.Serve("server", server),
	)
	if words != nil {
		lifecycle.Add(srv.Worker("filter", words.Run))
	}
	lifecycle.Add(srv.Hook("started", func(context.Context) error {
		bound := map[string]net.Addr{}
		for name, addr := range addrs {
			if a := addr(); a != nil {
				bound[name] = a
				logger.Info("listening", slog.String("listener", name), slog.String("address", a.String()))
			}
		}
		logger.Info("serving", slog.Any("apps", apps), slog.String("subject", cfg.NATS.RPCPrefix+"."+cfg.NATS.Subject))
		if p.options.Started != nil {
			p.options.Started(bound)
		}
		return nil
	}, nil))
	return lifecycle.Run(ctx)
}

// lazyIDs issues IDs from a generator that starts once the database is
// migrated.
type lazyIDs struct {
	g atomic.Pointer[ordo.Generator]
}

var errNoGenerator = errors.New("lark: message IDs are not available yet")

func (l *lazyIDs) Next() (int64, error) {
	g := l.g.Load()
	if g == nil {
		return 0, errNoGenerator
	}
	return g.Next()
}

func (l *lazyIDs) start(ctx context.Context, p *process) error {
	var source ordo.NodeSource
	if node := p.cfg.IDs.Node; node >= 0 {
		source = ordo.StaticNode(node)
	} else {
		// The lease lasts as long as the process, not the startup step.
		source = idgen.Leases{DB: p.db, Logger: p.logger}.Source(context.WithoutCancel(ctx))
	}
	g, err := ordo.NewGenerator(ctx, source, ordo.GeneratorConfig{})
	if err != nil {
		return fmt.Errorf("message IDs: %w", err)
	}
	p.logger.Info("message IDs", slog.Int64("node", g.Node()))
	l.g.Store(g)
	return nil
}

func (l *lazyIDs) stop(ctx context.Context) error {
	if g := l.g.Load(); g != nil {
		return g.Close(ctx)
	}
	return nil
}

func housekeep(ctx context.Context, service *chats.Service, every time.Duration, logger *slog.Logger) error {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := service.Housekeep(ctx); err != nil {
				logger.Warn("change logs not trimmed", slog.Any("error", err))
			}
		}
	}
}

// pushTargets returns ward's client and the cache of push tokens.
func (p *process) pushTargets() (*ward.Targets, *ward.Client, error) {
	httpClient := p.options.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: p.cfg.Ward.Timeout}
	}
	client := &ward.Client{URL: p.cfg.Ward.URL, Keys: p.cfg.SecretKeys(), HTTP: httpClient}
	targets, err := ward.NewTargets(client, p.cfg.Ward.TargetsCapacity, p.cfg.Ward.TargetsTTL)
	if err != nil {
		return nil, nil, err
	}
	if _, err := otelmemo.Observe(p.ins, "push_targets", targets); err != nil {
		return nil, nil, fmt.Errorf("telemetry: %w", err)
	}
	return targets, client, nil
}

// countedLimit counts the send limit's decisions in resil.calls, as
// otelresil names them.
type countedLimit struct {
	limit   chats.Limiter
	metrics *otelresil.Metrics
}

func (c countedLimit) Allow(ctx context.Context, key string) bool {
	ok := c.limit.Allow(ctx, key)
	var err error
	if !ok {
		err = resil.ErrLimited
	}
	_ = c.metrics.Count(ctx, "send", err)
	return ok
}

// senders returns a beam router per app with push providers.
func (p *process) senders() (map[string]delivery.Sender, error) {
	if p.options.Senders != nil {
		return p.options.Senders, nil
	}
	out := map[string]delivery.Sender{}
	for _, a := range p.cfg.Apps {
		providers := map[string]beam.Sender{}
		if c := a.Push.APNs; c != nil {
			s, err := apns.New(*c)
			if err != nil {
				return nil, fmt.Errorf("app %s: apns: %w", a.ID, err)
			}
			providers["apns"] = s
		}
		if c := a.Push.APNsSandbox; c != nil {
			sandbox := *c
			sandbox.Development = true
			s, err := apns.New(sandbox)
			if err != nil {
				return nil, fmt.Errorf("app %s: apns_sandbox: %w", a.ID, err)
			}
			providers["apns_sandbox"] = s
		}
		if c := a.Push.FCM; c != nil {
			s, err := fcm.New(*c)
			if err != nil {
				return nil, fmt.Errorf("app %s: fcm: %w", a.ID, err)
			}
			providers["fcm"] = s
		}
		if c := a.Push.WNS; c != nil {
			s, err := wns.New(*c)
			if err != nil {
				return nil, fmt.Errorf("app %s: wns: %w", a.ID, err)
			}
			providers["wns"] = s
		}
		if len(providers) > 0 {
			out[a.ID] = &beam.Router{Senders: providers}
		}
	}
	return out, nil
}

// uploadRules applies the defaults of each kind.
func uploadRules(u Uploads) chats.UploadRules {
	rule := func(c Upload, size int64, types ...string) chats.UploadRule {
		r := chats.UploadRule{MaxSize: c.MaxSize, ContentTypes: c.ContentTypes}
		if r.MaxSize <= 0 {
			r.MaxSize = size
		}
		if len(r.ContentTypes) == 0 {
			r.ContentTypes = types
		}
		return r
	}
	return chats.UploadRules{
		chat.Image: rule(u.Image, 20<<20, "image/*"),
		chat.File:  rule(u.File, 100<<20),
		chat.Audio: rule(u.Audio, 20<<20, "audio/*"),
		chat.Video: rule(u.Video, 200<<20, "video/*"),
	}
}

// wordLists loads the word lists, and reloads them as configured.
func wordLists(c Filter) (*comb.Live, error) {
	load := func() (comb.List, error) {
		var patterns []string
		for _, w := range c.Words {
			abs, err := filepath.Abs(w)
			if err != nil {
				return comb.List{}, err
			}
			patterns = append(patterns, strings.TrimPrefix(filepath.ToSlash(abs), "/"))
		}
		return comb.Load(rootFS(), patterns...)
	}
	var triggers []comb.Trigger
	if c.Reload > 0 {
		triggers = append(triggers, comb.Trigger(conf.Every(c.Reload)))
	}
	return comb.Watch(load, comb.Options{WholeWords: true}, triggers...)
}

func rootFS() fs.FS { return os.DirFS("/") }

// connect opens the NATS connection, which reconnects for as long as lark
// runs.
func connect(c NATS, logger *slog.Logger) (*natsgo.Conn, error) {
	opts := []natsgo.Option{
		natsgo.Name("lark"),
		natsgo.MaxReconnects(-1),
		natsgo.DisconnectErrHandler(func(_ *natsgo.Conn, err error) {
			if err != nil {
				logger.Warn("disconnected from NATS", slog.Any("error", err))
			}
		}),
		natsgo.ReconnectHandler(func(nc *natsgo.Conn) {
			logger.Info("reconnected to NATS", slog.String("server", nc.ConnectedUrlRedacted()))
		}),
	}
	if c.CredsFile != "" {
		opts = append(opts, natsgo.UserCredentials(c.CredsFile))
	}
	return natsgo.Connect(c.URL, opts...)
}

func internalHandler(lifecycle *srv.App, metrics http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /livez", srv.LiveHandler())
	mux.Handle("GET /readyz", lifecycle.ReadyHandler())
	mux.Handle("GET /metrics", metrics)
	return mux
}
