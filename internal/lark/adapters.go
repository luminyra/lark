package lark

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // registers pgx
	"github.com/luminyra/beam"
	"github.com/luminyra/beam/apns"
	"github.com/luminyra/beam/fcm"
	"github.com/luminyra/beam/wns"
	"github.com/luminyra/cask"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/ioc"
	"github.com/luminyra/lark/internal/adapter/delivery"
	"github.com/luminyra/lark/internal/adapter/meter"
	"github.com/luminyra/lark/internal/adapter/persistence"
	"github.com/luminyra/lark/internal/adapter/ward"
	"github.com/luminyra/moor"
	moornats "github.com/luminyra/moor/nats"
	"github.com/luminyra/obs/otelcask"
	"github.com/luminyra/obs/otelmemo"
	"github.com/luminyra/obs/otelresil"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/srv"
	wardsdk "github.com/luminyra/ward/sdk"
	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// natsConn is the NATS connection, which the container closes.
type natsConn struct{ *natsgo.Conn }

func (c natsConn) Close() error { c.Conn.Close(); return nil }

// The two outboxes: frames for connected devices, and push notifications.
type (
	frameOutbox struct{ *outbox.Outbox }
	pushOutbox  struct{ *outbox.Outbox }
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
		db, err := cask.Open("pgx", c.Need[Config]().Database, cask.Config{Dialect: cask.Postgres, Hook: otelcask.Hook(c.Need[*telemetry.Instruments]())})
		if err != nil {
			return nil, fmt.Errorf("database: %w", err)
		}
		return db, nil
	})
	c.Provide(func(c *ioc.Container) (*persistence.Store, error) { return persistence.New(c.Need[*cask.DB]()), nil })
	c.Provide(func(c *ioc.Container) (frameOutbox, error) {
		box, err := outbox.New(c.Need[*cask.DB]().Pool(), outbox.Config{Table: "lark_delivery", Dialect: outbox.Postgres})
		return frameOutbox{box}, err
	})
	c.Provide(func(c *ioc.Container) (pushOutbox, error) {
		box, err := outbox.New(c.Need[*cask.DB]().Pool(), outbox.Config{Table: "lark_push", Dialect: outbox.Postgres})
		return pushOutbox{box}, err
	})

	c.Provide(func(c *ioc.Container) (natsConn, error) {
		nc, err := connect(c.Need[Config]().NATS, c.Need[*slog.Logger]())
		if err != nil {
			return natsConn{}, fmt.Errorf("nats: %w", err)
		}
		return natsConn{nc}, nil
	})
	c.Provide(func(c *ioc.Container) (jetstream.JetStream, error) {
		js, err := jetstream.New(c.Need[natsConn]().Conn)
		if err != nil {
			return nil, fmt.Errorf("nats: %w", err)
		}
		return js, nil
	})
	// pier's routes and node inboxes, through which frames reach devices.
	c.Provide(func(c *ioc.Container) (*moornats.Locator, error) {
		locator, err := moornats.NewLocator(context.Background(), moornats.Config{JetStream: c.Need[jetstream.JetStream](), Bucket: c.Need[Config]().NATS.RoutesBucket})
		if err != nil {
			return nil, fmt.Errorf("routes: %w", err)
		}
		return locator, nil
	})
	c.Provide(func(c *ioc.Container) (*dovenats.Direct, error) {
		direct, err := dovenats.NewDirect(dovenats.DirectConfig{Conn: c.Need[natsConn]().Conn, Prefix: c.Need[Config]().NATS.PushPrefix})
		if err != nil {
			return nil, fmt.Errorf("push: %w", err)
		}
		return direct, nil
	})
	c.Provide(func(c *ioc.Container) (*moor.Router, error) {
		return &moor.Router{Locator: c.Need[*moornats.Locator](), Publisher: c.Need[*dovenats.Direct]()}, nil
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
		v, err := wardsdk.NewVerifier(verifierConfig(cfg))
		if err != nil {
			return nil, srv.UsageError(fmt.Errorf("auth: %w", err))
		}
		return v, nil
	})
	c.Provide(func(c *ioc.Container) (*ward.Client, error) {
		cfg := c.Need[Config]()
		client, err := ward.Dial(wardsdk.ClientConfig{Address: cfg.Ward.Address, SecretKeys: cfg.SecretKeys(), Insecure: cfg.Ward.Insecure}, cfg.Ward.Timeout)
		if err != nil {
			return nil, fmt.Errorf("ward: %w", err)
		}
		return client, nil
	})
	c.Provide(func(c *ioc.Container) (*ward.Targets, error) {
		cfg := c.Need[Config]()
		targets, err := ward.NewTargets(c.Need[*ward.Client](), cfg.Ward.TargetsCapacity, cfg.Ward.TargetsTTL)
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

// verifierConfig is what ward's verifier takes of cfg. Without jwks_url, the
// keys come from <issuer>/.well-known/jwks.json; with it, from jwks_url.
func verifierConfig(cfg Config) wardsdk.VerifierConfig {
	jwks := cfg.Auth.JWKS
	if cfg.Auth.JWKSURL != "" {
		jwks.Client = keysClient(strings.TrimSuffix(cfg.Auth.Issuer, "/")+"/.well-known/jwks.json", cfg.Auth.JWKSURL)
	}
	return wardsdk.VerifierConfig{
		Issuer: cfg.Auth.Issuer, Apps: cfg.AppIDs(), JWKS: jwks, Leeway: cfg.Auth.Leeway, GatewaySecrets: cfg.Auth.GatewaySecrets,
	}
}

// keysClient fetches the keys at to when asked for those at from. ward's
// SDK reads them from the issuer's URL, which a service inside the network
// may not reach.
func keysClient(from, to string) *http.Client {
	return &http.Client{Timeout: defaultKeysTimeout, Transport: rewrite{from: from, to: to, next: http.DefaultTransport}}
}

const defaultKeysTimeout = 10 * time.Second // as seal's own client

type rewrite struct {
	from, to string
	next     http.RoundTripper
}

func (r rewrite) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.String() == r.from {
		out := req.Clone(req.Context())
		u, err := out.URL.Parse(r.to)
		if err != nil {
			return nil, err
		}
		out.URL, out.Host = u, u.Host
		req = out
	}
	return r.next.RoundTrip(req)
}

// newSenders returns a beam router per app with push providers.
func newSenders(apps []App) (senders, error) {
	out := senders{}
	for _, a := range apps {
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
		natsgo.ErrorHandler(func(_ *natsgo.Conn, sub *natsgo.Subscription, err error) {
			attrs := []any{slog.Any("error", err)}
			if sub != nil {
				attrs = append(attrs, slog.String("subject", sub.Subject))
			}
			logger.Warn("NATS error", attrs...)
		}),
	}
	if c.CredsFile != "" {
		opts = append(opts, natsgo.UserCredentials(c.CredsFile))
	}
	return natsgo.Connect(c.URL, opts...)
}
