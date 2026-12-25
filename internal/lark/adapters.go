package lark

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/luminyra/cask"
	"github.com/luminyra/cask/postgres"
	"github.com/luminyra/disc"
	discovery "github.com/luminyra/disc/consul"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/ioc"
	"github.com/luminyra/lark/internal/adapter/delivery"
	"github.com/luminyra/lark/internal/adapter/meter"
	"github.com/luminyra/lark/internal/adapter/persistence"
	"github.com/luminyra/lark/internal/adapter/ward"
	"github.com/luminyra/lark/internal/application/chats"
	memonats "github.com/luminyra/memo/nats"
	"github.com/luminyra/moor"
	"github.com/luminyra/obs/otelcask"
	"github.com/luminyra/obs/oteldove"
	"github.com/luminyra/obs/otelmemo"
	"github.com/luminyra/obs/otelresil"
	"github.com/luminyra/obs/oteltrans"
	"github.com/luminyra/obs/telemetry"
	pier "github.com/luminyra/pier/sdk"
	"github.com/luminyra/seal/workload"
	"github.com/luminyra/srv"
	"github.com/luminyra/wake"
	wardsdk "github.com/luminyra/ward/sdk"
	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"go.opentelemetry.io/otel/metric"
)

// natsConn is the NATS connection, which the container closes, with the
// gauge that says whether it is up.
type natsConn struct {
	*natsgo.Conn
	gauge metric.Registration
}

func (c natsConn) Close() error {
	c.Conn.Close()
	return c.gauge.Unregister()
}

// devices is the delivery.Router and delivery.Locator of pier's SDK, which
// binds them on first use. Without a connection to NATS its methods fail at
// once, so that the relays wait their backoff and not a timeout for every
// frame.
type devices struct {
	*pier.Devices
	conn interface{ IsConnected() bool }
}

var errNoNATS = errors.New("lark: not connected to NATS")

// connected is errNoNATS while there is no connection.
func (d devices) connected() error {
	if !d.conn.IsConnected() {
		return errNoNATS
	}
	return nil
}

var (
	_ delivery.Router  = devices{}
	_ delivery.Locator = devices{}
)

func (d devices) Deliver(ctx context.Context, f moor.Frame, targets ...moor.Target) error {
	if err := d.connected(); err != nil {
		return err
	}
	router, err := d.Router(ctx)
	if err != nil {
		return err
	}
	return router.Deliver(ctx, f, targets...)
}

func (d devices) DeliverRoutes(ctx context.Context, f moor.Frame, routes []moor.Route, targets ...moor.Target) error {
	if err := d.connected(); err != nil {
		return err
	}
	router, err := d.Router(ctx)
	if err != nil {
		return err
	}
	return router.DeliverRoutes(ctx, f, routes, targets...)
}

func (d devices) Lookup(ctx context.Context, users ...string) ([]moor.Route, error) {
	if err := d.connected(); err != nil {
		return nil, err
	}
	locator, err := d.Locator(ctx)
	if err != nil {
		return nil, err
	}
	return locator.Lookup(ctx, users...)
}

// typing drops typing notices while there is no connection to NATS: they are
// not stored, and a member who types cannot do anything about it.
type typing struct {
	notices delivery.Typing
	devices devices
}

func (t typing) Typing(ctx context.Context, e chats.TypingEvent) error {
	if !t.devices.conn.IsConnected() {
		return nil
	}
	return t.notices.Typing(ctx, e)
}

// The three outboxes: frames for connected devices, push notifications,
// and the events other backends hear of.
type (
	frameOutbox struct{ *outbox.Outbox }
	pushOutbox  struct{ *outbox.Outbox }
	eventOutbox struct{ *outbox.Outbox }
)

// senders are the push providers of each app.
type senders map[string]delivery.Sender

func registerAdapters(c *ioc.Container) {
	c.Provide(func(c *ioc.Container) (*telemetry.Instruments, error) {
		cfg, o := c.Need[Config](), c.Need[Options]()
		tc := cfg.Telemetry
		// The internal listener serves /metrics.
		tc.Prometheus = tc.Prometheus || !cfg.Internal.Disabled
		ins, err := telemetry.Setup(context.Background(), tc, telemetry.WithService("lark", o.Version), telemetry.WithErrorLogger(c.Need[baseLogger]().Logger))
		if err != nil {
			return nil, fmt.Errorf("telemetry: %w", err)
		}
		return ins, nil
	})
	c.Provide(func(c *ioc.Container) (*meter.Metrics, error) {
		return meter.New(c.Need[*telemetry.Instruments]().MeterProvider()), nil
	})
	c.Provide(func(c *ioc.Container) (*otelresil.Metrics, error) {
		return otelresil.New(c.Need[*telemetry.Instruments]()), nil
	})
	c.Provide(func(c *ioc.Container) (*cask.DB, error) {
		db, err := cask.Open(postgres.Driver, c.Need[Config]().Database, cask.Config{Dialect: cask.Postgres, Hook: otelcask.Hook(c.Need[*telemetry.Instruments]())})
		if err != nil {
			return nil, fmt.Errorf("database: %w", err)
		}
		return db, nil
	})
	c.Provide(func(c *ioc.Container) (*persistence.Store, error) {
		return persistence.New(c.Need[*cask.DB](), persistence.Indexed(c.Need[Config]().Search.Enabled)), nil
	})
	c.Provide(func(c *ioc.Container) (frameOutbox, error) {
		box, err := outbox.New(c.Need[*cask.DB]().Pool(), outbox.Config{Table: "lark_delivery", Dialect: outbox.Postgres})
		return frameOutbox{box}, err
	})
	c.Provide(func(c *ioc.Container) (pushOutbox, error) {
		box, err := outbox.New(c.Need[*cask.DB]().Pool(), outbox.Config{Table: "lark_push", Dialect: outbox.Postgres})
		return pushOutbox{box}, err
	})
	c.Provide(func(c *ioc.Container) (eventOutbox, error) {
		box, err := outbox.New(c.Need[*cask.DB]().Pool(), outbox.Config{Table: "lark_events", Dialect: outbox.Postgres})
		return eventOutbox{box}, err
	})

	c.Provide(func(c *ioc.Container) (natsConn, error) {
		nc, err := connect(c.Need[Config]().NATS, c.Need[*slog.Logger]())
		if err != nil {
			return natsConn{}, fmt.Errorf("nats: %w", err)
		}
		gauge, err := oteldove.ObserveConnection(c.Need[*telemetry.Instruments](), "nats", nc)
		if err != nil {
			nc.Close()
			return natsConn{}, fmt.Errorf("nats: %w", err)
		}
		return natsConn{Conn: nc, gauge: gauge}, nil
	})
	c.Provide(func(c *ioc.Container) (jetstream.JetStream, error) {
		js, err := jetstream.New(c.Need[natsConn]().Conn)
		if err != nil {
			return nil, fmt.Errorf("nats: %w", err)
		}
		return js, nil
	})
	// pier's routes and node inboxes, through which frames reach devices:
	// pier's SDK opens the route bucket read-only, once a pier node has
	// created it, and binds again after a failure.
	c.Provide(func(c *ioc.Container) (devices, error) {
		cfg, nc := c.Need[Config]().NATS, c.Need[natsConn]()
		d, err := pier.New(pier.Config{Conn: nc.Conn, PushPrefix: cfg.PushPrefix, RoutesBucket: cfg.RoutesBucket})
		if err != nil {
			return devices{}, fmt.Errorf("routes: %w", err)
		}
		return devices{Devices: d, conn: nc}, nil
	})
	// The requests that pier forwards.
	c.Provide(func(c *ioc.Container) (*dovenats.Exchange, error) {
		exchange, err := dovenats.NewExchange(dovenats.ExchangeConfig{Conn: c.Need[natsConn]().Conn, Prefix: c.Need[Config]().NATS.RPCPrefix})
		if err != nil {
			return nil, fmt.Errorf("rpc: %w", err)
		}
		return exchange, nil
	})

	// ward: its keys and gateway secrets check callers, and its gRPC API
	// holds the push tokens, read with the apps' secret keys and cached.
	c.Provide(func(c *ioc.Container) (*wardsdk.Verifier, error) {
		cfg := c.Need[Config]()
		v, err := wardsdk.NewVerifier(verifierConfig(cfg, c.Need[membership]().identity))
		if err != nil {
			return nil, srv.UsageError(fmt.Errorf("auth: %w", err))
		}
		return v, nil
	})
	c.Provide(func(c *ioc.Container) (consoleVerifier, error) {
		cfg := c.Need[Config]()
		vc := verifierConfig(cfg, c.Need[membership]().identity)
		vc.Apps, vc.GatewaySecrets = []string{cfg.Console.App}, nil
		v, err := wardsdk.NewVerifier(vc)
		if err != nil {
			return consoleVerifier{}, srv.UsageError(fmt.Errorf("console: %w", err))
		}
		return consoleVerifier{v}, nil
	})
	// The audit log of the console.
	c.Provide(func(c *ioc.Container) (*wake.Recorder, error) {
		store, err := wake.NewSQL(c.Need[*cask.DB](), wake.SQLConfig{Table: "lark_audit"})
		if err != nil {
			return nil, fmt.Errorf("audit: %w", err)
		}
		return wake.New(store, wake.Options{})
	})
	c.Provide(func(c *ioc.Container) (membership, error) {
		cfg, logger := c.Need[Config](), c.Need[*slog.Logger]()
		d, a, err := discovery.Join(cfg.Discovery, "lark", nil, logger)
		if err != nil {
			return membership{}, srv.UsageError(fmt.Errorf("discovery: %w", err))
		}
		id, err := workload.New(cfg.Identity, "lark", logger)
		if err != nil {
			return membership{}, srv.UsageError(fmt.Errorf("identity: %w", err))
		}
		return membership{discoverer: d, announcer: a, identity: id}, nil
	})
	c.Provide(func(c *ioc.Container) (*ward.Client, error) {
		cfg := c.Need[Config]()
		opts := oteltrans.Client(c.Need[*telemetry.Instruments](), oteltrans.ClientConfig{
			Name: "ward", Discoverer: c.Need[membership]().discoverer, Timeout: cfg.Ward.Timeout, Metrics: c.Need[*otelresil.Metrics](),
			Identity: c.Need[membership]().identity,
		})
		client, err := ward.Dial(wardsdk.ClientConfig{Address: cfg.Ward.Address, SecretKeys: cfg.SecretKeys(), Insecure: cfg.Ward.Insecure}, opts, cfg.Ward.Timeout)
		if err != nil {
			return nil, fmt.Errorf("ward: %w", err)
		}
		return client, nil
	})
	c.Provide(func(c *ioc.Container) (*ward.Targets, error) {
		cfg := c.Need[Config]()
		bus, err := memonats.NewBroadcaster(c.Need[natsConn]().Conn, memonats.BroadcasterConfig{Name: cfg.Ward.Events.SubjectPrefix + ".lark.push_targets"})
		if err != nil {
			return nil, err
		}
		targets, err := ward.NewTargets(c.Need[*ward.Client](), cfg.Ward.TargetsCapacity, cfg.Ward.TargetsTTL, bus)
		if err != nil {
			return nil, err
		}
		if _, err := otelmemo.Observe(c.Need[*telemetry.Instruments](), "push_targets", targets); err != nil {
			_ = targets.Close()
			return nil, fmt.Errorf("telemetry: %w", err)
		}
		return targets, nil
	})
	c.Provide(func(c *ioc.Container) (senders, error) {
		if s := c.Need[Options]().Senders; s != nil {
			return s, nil
		}
		return newSenders(c.Need[Config]().Apps)
	})
}

// consoleVerifier checks the access tokens of the console's app, and takes no
// gateway's word for who is calling.
type consoleVerifier struct{ *wardsdk.Verifier }

// verifierConfig is what ward's verifier takes of cfg. Without jwks_url, the
// keys come from <issuer>/.well-known/jwks.json; with it, from jwks_url. With
// an identity they come from ward itself, over mutual TLS.
func verifierConfig(cfg Config, id *workload.Identity) wardsdk.VerifierConfig {
	jwks := cfg.Auth.JWKS
	if id != nil {
		jwks.Client = id.HTTPClient("ward")
	}
	return wardsdk.VerifierConfig{
		Issuer: cfg.Auth.Issuer, Apps: cfg.AppIDs(), JWKSURL: cfg.Auth.JWKSURL, JWKS: jwks, Leeway: cfg.Auth.Leeway,
		GatewaySecrets: cfg.Auth.GatewaySecrets,
	}
}

// newSenders returns a beam router per app with push providers.
func newSenders(apps []App) (senders, error) {
	out := senders{}
	for _, a := range apps {
		if !a.Push.Configured() {
			continue
		}
		router, err := a.Push.Router()
		if err != nil {
			return nil, fmt.Errorf("app %s: %w", a.ID, err)
		}
		out[a.ID] = router
	}
	return out, nil
}

// connect opens the NATS connection, which connects in the background, also
// for the first time, for as long as lark runs. lark serves its HTTP and gRPC
// API without it, and what it has to send waits in the outboxes, so a missing
// connection is a metric and lines in the log, not a reason to stop.
func connect(c NATS, logger *slog.Logger) (*natsgo.Conn, error) {
	return dovenats.Connect(dovenats.Connection{URL: c.URL, CredsFile: c.CredsFile}, dovenats.ConnectOptions{Name: "lark", Logger: logger, Retry: true})
}

// membership is lark's place among the services: the discoverer of the
// disc:/// addresses it calls, and the announcer of its own, each nil
// without discovery, and its identity, nil without one.
type membership struct {
	discoverer disc.Discoverer
	announcer  *disc.Announcer
	identity   *workload.Identity
}
