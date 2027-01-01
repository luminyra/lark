package lark

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/conf"
	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/ioc"
	adminv1 "github.com/luminyra/lark/api/gen/go/lark/admin/v1"
	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/lark/internal/adapter/delivery"
	"github.com/luminyra/lark/internal/adapter/live"
	"github.com/luminyra/lark/internal/adapter/meter"
	"github.com/luminyra/lark/internal/adapter/persistence"
	"github.com/luminyra/lark/internal/adapter/persistence/migrations"
	"github.com/luminyra/lark/internal/adapter/ward"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/application/console"
	"github.com/luminyra/lark/internal/application/settings"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/lark/internal/port/api"
	"github.com/luminyra/lark/internal/port/mcp"
	"github.com/luminyra/lark/internal/port/rpc"
	"github.com/luminyra/lark/internal/port/socket"
	"github.com/luminyra/obs/oteldove"
	"github.com/luminyra/obs/otelresil"
	"github.com/luminyra/obs/oteltrans"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/resil"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/srv"
	"github.com/luminyra/tick"
	"github.com/luminyra/trans"
	"github.com/luminyra/trans/rest"
	"github.com/luminyra/trans/rpc/mw"
	"github.com/luminyra/wake"
	wardsdk "github.com/luminyra/ward/sdk/go"
	"github.com/luminyra/ward/sdk/go/apps"
	"github.com/nats-io/nats.go/jetstream"
)

// Service is the assembled lark process. srv runs it: the internal
// listener first, so that lark answers /livez while it migrates; then the
// migrations, the message IDs, the relays of frames, notifications and,
// with events on, events, housekeeping, ward's events, the socket
// responder and the API server.
// The container closes the resources after Run returns.
type Service struct {
	lifecycle       *srv.App
	webhook         *apps.Webhook
	logger          *slog.Logger
	verifiesGateway bool
}

// Watch reloads live while the service runs and applies the webhook secrets
// of a new configuration. A change of any other setting is logged as one
// that waits for a restart; an invalid configuration is logged and not
// applied. Call Watch before Run.
func (s *Service) Watch(live *conf.Live[Config]) {
	live.OnChange(func(_, next *Config) {
		if err := s.webhook.Apply(next.Ward.Webhook.Secrets, next.Ward.Webhook.AppSecrets); err != nil {
			s.logger.Error("configuration not applied", slog.Any("error", err))
			return
		}
		s.warnUnsigned()
		s.logger.Info("configuration reloaded")
	})
	live.OnError(func(err error) {
		if errors.Is(err, conf.ErrRestart) {
			s.logger.Warn("configuration change takes effect after a restart", slog.Any("error", err))
			return
		}
		s.logger.Error("configuration not reloaded; the previous one stays", slog.Any("error", err))
	})
	s.lifecycle.Add(srv.Worker("config", live.Run))
}

func (s *Service) warnUnsigned() {
	if !s.verifiesGateway {
		s.logger.Warn("lark: gateway identity verification disabled")
	}
}
func (s *Service) status(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"identity_verification": s.verifiesGateway})
}

// Run serves until ctx ends, then shuts down gracefully.
func (s *Service) Run(ctx context.Context) error { return s.lifecycle.Run(ctx) }

func registerService(c *ioc.Container) {
	c.Provide(func(c *ioc.Container) (*Service, error) {
		cfg, logger, db := c.Need[Config](), c.Need[*slog.Logger](), c.Need[*cask.DB]()
		service, use := c.Need[*chats.Service](), c.Need[*live.Settings]()
		life := cfg.Lifecycle
		life.Logger = logger
		announcer := c.Need[membership]().announcer
		if announcer != nil && life.WithdrawTimeout == 0 {
			// The announcer withdraws the registration before the service
			// drains, within its own timeout.
			life.WithdrawTimeout = cmp.Or(cfg.Discovery.Announce.Timeout, 5*time.Second)
		}
		lifecycle, err := srv.New(life)
		if err != nil {
			return nil, srv.UsageError(fmt.Errorf("lifecycle: %w", err))
		}
		lifecycle.Check("postgres", db.Ping)
		s := &Service{verifiesGateway: len(cfg.Auth.GatewaySecrets) > 0, lifecycle: lifecycle, webhook: &apps.Webhook{Events: noted(c.Need[*wardsdk.Ended](), allEvents(service, newAppGone(c))), Logger: logger}, logger: logger}
		if err := s.webhook.Apply(cfg.Ward.Webhook.Secrets, cfg.Ward.Webhook.AppSecrets); err != nil {
			return nil, srv.UsageError(err)
		}

		s.warnUnsigned()
		if cfg.Ward.Address == "" {
			logger.Warn("without ward.address, push tokens cannot be read and no push notification is sent")
		}
		addrs := map[string]func() net.Addr{}
		if !cfg.Internal.Disabled {
			internal := lifecycle.InternalServer(cfg.Internal.Addr, map[string]http.Handler{
				"GET /status":                   http.HandlerFunc(s.status),
				"GET /metrics":                  c.Need[*telemetry.Instruments]().PrometheusHandler(),
				"POST " + cfg.Ward.Webhook.Path: s.webhook,
			})
			addrs["internal"] = internal.Addr
			lifecycle.Add(srv.Serve("internal", internal))
		}
		server, err := newServer(c, lifecycle)
		if err != nil {
			return nil, err
		}
		addrs["http"], addrs["grpc"] = server.HTTPAddr, server.GRPCAddr
		responder, err := newResponder(c)
		if err != nil {
			return nil, err
		}
		frames, pushes := newRelays(c)
		ids := c.Need[*lazyIDs]()
		jobs := &tick.Scheduler{Logger: logger}
		jobs.Add(
			tick.Job{Name: "housekeeping", Schedule: tick.Every(cfg.Sync.Housekeeping), Run: service.Housekeep},
			tick.Job{Name: "unused uploads", Schedule: tick.Every(cfg.Sync.Housekeeping), Run: service.DeletePendingUploads},
			tick.Job{Name: "deleted apps", Schedule: tick.Every(cmp.Or(c.Need[Options]().AppSweep, time.Hour)), Run: newSweep(c).Run},
			tick.Job{Name: "streams", Schedule: tick.Every(cfg.Streams.Sweep), Run: func(ctx context.Context) error { return endIdleStreams(ctx, service) }},
		)
		if cfg.Console.App != "" {
			audit, queries := c.Need[*wake.Recorder](), c.Need[*console.Service]()
			jobs.Add(
				tick.Job{Name: "message counts", Schedule: tick.Every(countInterval), Run: queries.CountMessages},
				tick.Job{Name: "audit log", Schedule: tick.Every(cfg.Sync.Housekeeping), Run: func(ctx context.Context) error {
					_, err := audit.Retain(ctx, func(string) time.Duration { return cfg.Console.AuditRetention })
					return err
				}},
			)
		}
		lifecycle.Add(
			srv.Hook("migrations", func(ctx context.Context) error { return db.Migrate(ctx, migrations.FS) }, nil),
			srv.Hook("settings", func(ctx context.Context) error {
				return loadSettings(ctx, c.Need[*persistence.Store]().Settings(), c.Need[*safe.Keyring](), use, logger)
			}, nil),
			srv.Worker("settings-watch", use.Run),
			srv.Hook("ids", func(ctx context.Context) error { return ids.start(ctx, cfg.IDs.Node, db, logger) }, ids.stop),
			srv.Serve("delivery", frames),
			srv.Serve("push", pushes),
			// A run that shutdown cuts short goes on with the next one.
			srv.Hook("jobs", jobs.Start, func(context.Context) error { return jobs.Close() }),
		)
		if cfg.Search.Enabled {
			lifecycle.Add(srv.Worker("search index", func(ctx context.Context) error {
				return indexMessages(ctx, service.IndexMessages, cfg.Search.BatchSize, cfg.Search.Interval, logger)
			}))
		}
		if cfg.Events.Enabled {
			lifecycle.Add(srv.Serve("events", newEventRelay(c)))
		}
		if !cfg.Ward.Events.Disabled {
			consumers, err := eventConsumers(cfg.Ward.Events, c.Need[jetstream.JetStream](), service, newAppGone(c), logger)
			if err != nil {
				return nil, fmt.Errorf("ward.events: %w", err)
			}
			lifecycle.Add(consumers)
			ended, err := endedConsumer(cfg.Ward.Events, c.Need[jetstream.JetStream](), replica(cfg), c.Need[*wardsdk.Ended](), logger)
			if err != nil {
				return nil, fmt.Errorf("ward.events: %w", err)
			}
			lifecycle.Add(srv.Serve("ward-ended-events", ended))
		}
		lifecycle.Add(
			srv.Serve("socket", responder),
			srv.Serve("server", server),
		)
		if announcer != nil {
			// After the listeners, so that the registration is withdrawn
			// first.
			lifecycle.Add(srv.Serve("announce", announcer))
		}
		started := c.Need[Options]().Started
		lifecycle.Add(srv.Hook("started", func(context.Context) error {
			bound := map[string]net.Addr{}
			for name, addr := range addrs {
				if a := addr(); a != nil {
					bound[name] = a
					logger.Info("listening", slog.String("listener", name), slog.String("address", a.String()))
				}
			}
			logger.Info("serving", slog.Any("apps", use.On()), slog.String("subject", cfg.NATS.RPCPrefix+"."+cfg.NATS.Subject))
			if started != nil {
				started(bound)
			}
			return nil
		}, nil))
		return s, nil
	})
}

// countInterval is how often the messages sent since are counted into their
// days, for the console's overview.
const countInterval = time.Minute

// replica names this process among lark's replicas: POD_NAME, or the name of
// the host.
func replica(cfg Config) string {
	if cfg.Ward.Events.Replica != "" {
		return cfg.Ward.Events.Replica
	}
	if pod := os.Getenv("POD_NAME"); pod != "" {
		return pod
	}
	host, _ := os.Hostname()
	return cmp.Or(host, "lark")
}

// newAPI returns the methods of ChatService, metered as transport's.
func newAPI(c *ioc.Container, transport string) *api.API {
	return &api.API{Chats: c.Need[*chats.Service](), Metrics: c.Need[*meter.Metrics](), Transport: transport}
}

// newServer serves lark.chat.v1.ChatService over gRPC and HTTP/JSON, for
// callers with ward's access tokens or a gateway's signed identity, and, with
// a console, lark.admin.v1.AdminService for its operators, over mutual TLS
// when lark has an identity.
func newServer(c *ioc.Container, lifecycle *srv.App) (*rest.Server, error) {
	cfg, logger := c.Need[Config](), c.Need[*slog.Logger]()
	auth := rpc.Auth{Apps: c.Need[*live.Settings](), Verifier: c.Need[*apps.Verifier]()}
	var operators *rpc.Operators
	var httpMiddleware []func(http.Handler) http.Handler
	handlers := map[string]http.Handler{}
	var tools http.Handler // of the console, set once the gateway has its methods
	crossOrigin := http.NewCrossOriginProtection()
	if k := cfg.Console; k.App != "" {
		operators = &rpc.Operators{Verifier: c.Need[consoleVerifier]().Verifier, AdminRoles: k.AdminRoles, SettingsRoles: k.SettingsRoles, ViewerRoles: k.ViewerRoles}
		handlers[mcp.Path] = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { tools.ServeHTTP(w, r) })
		if len(k.CORSOrigins) > 0 {
			httpMiddleware = append(httpMiddleware, consoleCORS(k.CORSOrigins))
		}
		for _, o := range k.CORSOrigins {
			if err := crossOrigin.AddTrustedOrigin(o); err != nil {
				return nil, srv.UsageError(fmt.Errorf("console.cors_origins: %w", err))
			}
		}
	}
	id, middleware := c.Need[membership]().identity, rpc.Middleware(auth, operators, logger)
	if id != nil {
		// The calling service, such as the gateway, by its certificate or
		// service token, apart from the user or app in authorization.
		middleware = append([]mw.Server{mw.Workload(id.Authenticate)}, middleware...)
		httpMiddleware = append(httpMiddleware, id.HTTP)
		lifecycle.Add(srv.Worker("identity", id.Run))
	}
	var server *rest.Server
	server = rest.NewServer(rest.ServerOptions{
		GRPCAddr: cfg.GRPC.Addr, HTTPAddr: cfg.HTTP.Addr, Logger: logger,
		GRPCTLS: id.ServerTLS(), TLSConfig: id.ServerTLS(), HTTPMiddleware: httpMiddleware,
		Middleware: middleware,
		Gateway:    rest.Options{ForwardHeaders: rpc.ForwardHeaders, CrossOrigin: crossOrigin, BodyReadTimeout: cfg.HTTP.BodyTimeout},
		WrapGateway: func(next http.Handler) http.Handler {
			return rpc.TokenFirst(auth, func(w http.ResponseWriter, r *http.Request, err error) { server.Gateway().WriteError(w, r, err) }, next)
		},
		Handlers:        handlers,
		Ready:           lifecycle.ReadyHandler(),
		Instrumentation: oteltrans.Instrumentation(c.Need[*telemetry.Instruments]()),
		TrustedProxies:  cfg.HTTP.TrustedProxies,
	})
	if err := chatv1.RegisterChatServiceTrans(server.Gateway(), &rpc.Server{API: newAPI(c, "http"), Auth: auth}); err != nil {
		return nil, err
	}
	if operators != nil {
		if err := adminv1.RegisterAdminServiceTrans(server.Gateway(), &rpc.ConsoleServer{
			Console: c.Need[*console.Service](), Chats: c.Need[*chats.Service](), Settings: c.Need[*settings.Service](), Live: c.Need[*live.Settings](),
			MaxPushWait: cfg.Push.MaxWait, Defaults: userLimits(cfg),
		}); err != nil {
			return nil, err
		}
		var err error
		if tools, err = mcp.New(server.Gateway(), operators.Verifier.HTTP, c.Need[Options]().Version, logger); err != nil {
			return nil, err
		}
	}
	// gRPC alone: the service declares no HTTP binding.
	err := chatv1.RegisterAdminServiceTrans(server.Gateway(), &rpc.AdminServer{Chats: c.Need[*chats.Service](), Auth: auth})
	return server, err
}

// consoleCORS lets pages of origins call the console's service, and nothing
// else of lark's.
func consoleCORS(origins []string) trans.Middleware {
	return trans.PathPrefix("/v1/admin/", trans.CORS(trans.CORSConfig{
		AllowedOrigins: origins, AllowedMethods: []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete},
		AllowedHeaders: []string{"Authorization", "Content-Type"}, MaxAge: time.Hour,
	}))
}

// newResponder answers the requests that pier forwards, in the queue group
// of lark's replicas.
func newResponder(c *ioc.Container) (*dove.Responder, error) {
	cfg := c.Need[Config]()
	exchange := c.Need[*dovenats.Exchange]()
	info := dove.SourceInfo{System: "nats", Topic: cfg.NATS.Subject, Group: cfg.NATS.Queue}
	calls, err := newCalls(c.Need[natsConn](), info, func() (dove.CallReceiver, error) {
		return exchange.Answer(cfg.NATS.Subject, cfg.NATS.Queue)
	})
	if err != nil {
		return nil, err
	}
	h := &socket.Handler{API: newAPI(c, "socket"), Apps: c.Need[*live.Settings]()}
	if len(cfg.Auth.GatewaySecrets) > 0 {
		h.Gateway = c.Need[*apps.Verifier]()
	}
	return dove.NewResponder(calls, h.Reply, dove.ResponderConfig{
		Concurrency: cfg.NATS.Concurrency, Middleware: []dove.Middleware{oteldove.ResponderMiddleware(c.Need[*telemetry.Instruments]())},
		Logger: c.Need[*slog.Logger](),
	}), nil
}

// newRelays relays committed frames to the devices, and staged
// notifications to the push services. Notifications and their retries are
// staged in transactions of their own, after which this replica's push
// relay looks at once.
func newRelays(c *ioc.Container) (frames, pushes *outbox.Relay) {
	cfg, logger, db := c.Need[Config](), c.Need[*slog.Logger](), c.Need[*cask.DB]()
	metrics, retries := c.Need[*meter.Metrics](), c.Need[*otelresil.Metrics]()
	store, targets, use := c.Need[*persistence.Store](), c.Need[*ward.Targets](), c.Need[*live.Settings]()
	frameBox, pushBox := c.Need[frameOutbox](), c.Need[pushOutbox]()
	pushPublisher := pushBox.TxPublisher(db.TxOf)
	stagePush := func(ctx context.Context, msg dove.Message) error {
		return db.Tx(ctx, func(ctx context.Context) error {
			db.AfterCommit(ctx, func(context.Context) { pushBox.Wake() })
			return pushPublisher.Publish(ctx, msg)
		})
	}
	frames = frameBox.Relay(&delivery.Frames{
		Router: c.Need[devices](), Locator: c.Need[devices](), Members: store, Stage: stagePush,
		FullPushLimit: cfg.Delivery.FullPushLimit, Metrics: metrics,
	}, outbox.RelayConfig{
		Interval: cfg.Delivery.Interval, BatchSize: cfg.Delivery.BatchSize, Concurrency: cfg.Delivery.Concurrency, Retention: cfg.Delivery.Retention,
		Retry: retries.Retry("delivery", resil.Retry{Delay: 100 * time.Millisecond, MaxDelay: 5 * time.Second}), Claimer: frameBox.Claimer(), Logger: logger,
	})
	pushes = pushBox.Relay(&delivery.Push{
		Store: store, Targets: targets, Ward: c.Need[*ward.Client](), Senders: c.Need[delivery.Senders](), Stage: stagePush,
		Machines:     chat.Machines(cfg.Users.MachinePrefixes),
		HidePreviews: func(app string) bool { return use.App(app).HidePreviews }, Texts: cfg.Push.Texts, TTL: cfg.Push.TTL, MaxAttempts: cfg.Push.MaxAttempts, MaxWait: cfg.Push.MaxWait,
		Metrics: metrics, Logger: logger,
	}, outbox.RelayConfig{
		Interval: cfg.Push.Interval, BatchSize: cfg.Push.BatchSize, Concurrency: cfg.Push.Concurrency, Retention: cfg.Push.Retention,
		Retry: retries.Retry("push", resil.Retry{
			Delay: time.Second, MaxDelay: time.Minute,
			// What waits for an operator holds up no lane meanwhile.
			Retryable: func(err error) bool { return !errors.Is(err, delivery.ErrWaiting) },
		}), Claimer: pushBox.Claimer(), Logger: logger,
	})
	return frames, pushes
}

// endIdleStreams ends the streams that their senders left idle, a batch at a
// time until none is left.
func endIdleStreams(ctx context.Context, service *chats.Service) error {
	const batch = 100
	for {
		if n, err := service.ExpireStreams(ctx, batch); err != nil || n < batch {
			return err
		}
	}
}

// indexMessages indexes the messages that are not, a batch at a time until
// none is left, then looks again every interval. After each batch it rests
// as long as the batch took, so that a long backlog takes at most half of a
// database connection.
func indexMessages(ctx context.Context, index func(context.Context, int) (int, error), batch int, every time.Duration, logger *slog.Logger) error {
	for ctx.Err() == nil {
		start := time.Now()
		n, err := index(ctx, batch)
		wait := every
		switch {
		case err != nil && ctx.Err() == nil:
			logger.WarnContext(ctx, "messages not indexed for search", slog.Any("error", err))
		case n == batch:
			wait = min(every, time.Since(start))
		}
		resil.Sleep(ctx, wait)
	}
	return nil
}
