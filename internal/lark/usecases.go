package lark

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/ioc"
	"github.com/luminyra/lark/internal/adapter/delivery"
	"github.com/luminyra/lark/internal/adapter/feed"
	"github.com/luminyra/lark/internal/adapter/idgen"
	"github.com/luminyra/lark/internal/adapter/live"
	"github.com/luminyra/lark/internal/adapter/meter"
	"github.com/luminyra/lark/internal/adapter/persistence"
	"github.com/luminyra/lark/internal/adapter/quota"
	"github.com/luminyra/lark/internal/adapter/storage"
	"github.com/luminyra/lark/internal/adapter/ward"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/application/console"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/obs/otelresil"
	"github.com/luminyra/ordo"
	"github.com/luminyra/resil"
	resilnats "github.com/luminyra/resil/nats"
	"github.com/luminyra/silo"
	"github.com/luminyra/wake"
	"github.com/luminyra/writ/writsql"
	"github.com/nats-io/nats.go/jetstream"
)

func registerUseCases(c *ioc.Container) {
	c.Provide(func(c *ioc.Container) (*lazyIDs, error) { return &lazyIDs{}, nil })
	c.Provide(func(c *ioc.Container) (*chats.Service, error) {
		cfg, logger, db := c.Need[Config](), c.Need[*slog.Logger](), c.Need[*cask.DB]()
		frames, metrics := c.Need[frameOutbox](), c.Need[*meter.Metrics]()
		options := chats.Options{
			Store: c.Need[*persistence.Store](), IDs: c.Need[*lazyIDs](),
			Events: delivery.Events{}, Apps: c.Need[*live.Settings](),
			Typing:      typing{notices: delivery.Typing{Router: c.Need[devices](), Metrics: metrics}, devices: c.Need[devices]()},
			PushTargets: c.Need[*ward.Targets](),
			Limits: chat.Limits{
				MaxTextBytes: cfg.Messages.MaxTextBytes, MaxCustomBytes: cfg.Messages.MaxCustomBytes, MaxMentions: cfg.Messages.MaxMentions,
			},
			Attributes: chat.AttributeLimits{
				MaxCount: cfg.Attributes.MaxCount, MaxKeyBytes: cfg.Attributes.MaxKeyBytes, MaxValueBytes: cfg.Attributes.MaxValueBytes,
			},
			Streams:          chats.StreamRules{IdleTimeout: cfg.Streams.IdleTimeout, Retention: cfg.Streams.Retention, MaxActive: cfg.Streams.MaxActive},
			Search:           chats.SearchRules{Enabled: cfg.Search.Enabled, Timeout: cfg.Search.Timeout},
			GroupIDRetention: cfg.Groups.ClientIDRetention,
			LargeGroup:       cfg.Delivery.FullPushLimit,
			AnonymizeDeleted: cfg.Users.OnDelete == "anonymize",
			SyncMargin:       cfg.Sync.Margin, SyncRetention: cfg.Sync.Retention, TypingTTL: cfg.Messages.TypingTTL,
			Uploads: uploadRules(cfg.Uploads), UploadQuota: chats.UploadQuota{Uploads: cfg.Uploads.DailyCount, Bytes: cfg.Uploads.DailyBytes},
			Logger: logger,
			Layers: layers(c),
		}
		// A command stages its frames in the delivery outbox and, with
		// events on, lark's events in the events outbox, in its own
		// transaction. Neither carries writ's headers: frames are lark's
		// own, and events keep the headers of the event module.
		sinks := []writsql.Sink{writsql.Outbox(db, frames.Outbox, delivery.Map, writsql.WithoutHeaders())}
		if e := cfg.Events; e.Enabled {
			mapper := feed.Mapper{Prefix: e.SubjectPrefix, Content: e.IncludeContent}
			sinks = append(sinks, writsql.Outbox(db, c.Need[eventOutbox]().Outbox, mapper.Map, writsql.WithoutHeaders()))
		}
		options.Commit = writsql.CommitTo(db, sinks...)
		if cfg.Console.App != "" {
			options.Audit = c.Need[*wake.Recorder]()
		}
		// The groups that users make are always counted: each app sets how many.
		{
			window := max(chats.QuotaWindow, cfg.Limits.SendWindow, cfg.Limits.TypingWindow, cfg.Streams.AppendWindow, cfg.Limits.SearchWindow, cfg.Limits.ReportWindow)
			js := c.Need[jetstream.JetStream]()
			counters, err := newCounters(c.Need[natsConn](), func(ctx context.Context) (resil.CounterStore, error) {
				return resilnats.NewCounterStore(ctx, resilnats.CounterConfig{JetStream: js, Stream: cfg.Limits.Stream, MaxWindow: window})
			}, logger)
			if err != nil {
				return nil, fmt.Errorf("limits: %w", err)
			}
			metrics := c.Need[*otelresil.Metrics]()
			options.Quota = quota.New(counters, logger)
			if cfg.Limits.SendRate > 0 {
				if options.SendLimit, err = sharedLimit(counters, "send", cfg.Limits.SendRate, cfg.Limits.SendWindow, metrics, logger); err != nil {
					return nil, err
				}
			}
			if cfg.Limits.TypingRate > 0 {
				if options.TypingLimit, err = sharedLimit(counters, "typing", cfg.Limits.TypingRate, cfg.Limits.TypingWindow, metrics, logger); err != nil {
					return nil, err
				}
			}
			if cfg.Streams.AppendRate > 0 {
				if options.AppendLimit, err = sharedLimit(counters, "append", cfg.Streams.AppendRate, cfg.Streams.AppendWindow, metrics, logger); err != nil {
					return nil, err
				}
			}
			if cfg.Search.Enabled && cfg.Limits.SearchRate > 0 {
				if options.SearchLimit, err = sharedLimit(counters, "search", cfg.Limits.SearchRate, cfg.Limits.SearchWindow, metrics, logger); err != nil {
					return nil, err
				}
			}
			if cfg.Limits.ReportRate > 0 {
				if options.ReportLimit, err = sharedLimit(counters, "report", cfg.Limits.ReportRate, cfg.Limits.ReportWindow, metrics, logger); err != nil {
					return nil, err
				}
			}
		}
		if cfg.Storage != nil {
			bucket, err := silo.New(*cfg.Storage)
			if err != nil {
				return nil, fmt.Errorf("storage: %w", err)
			}
			options.Storage = storage.Storage{Client: bucket, UploadTTL: cfg.Uploads.UploadTTL, DownloadTTL: cfg.Uploads.DownloadTTL}
		}
		return chats.New(options)
	})
	c.Provide(func(c *ioc.Container) (*console.Service, error) {
		cfg := c.Need[Config]()
		return &console.Service{
			Store: c.Need[*persistence.Store](), Audit: c.Need[*wake.Recorder](), Apps: c.Need[*live.Settings](),
			FirstID: ordo.Layout{}.FirstAt, Margin: cfg.Sync.Margin,
		}, nil
	})
}

// sharedLimit counts each user's calls of a kind, such as send, across
// replicas in the JetStream stream of counters.
func sharedLimit(counters resil.CounterStore, name string, rate int, window time.Duration, metrics *otelresil.Metrics, logger *slog.Logger) (chats.Limiter, error) {
	limiter, err := resil.NewSharedLimiter(counters, name, metrics.SharedLimiterConfig(name, resil.SharedLimiterConfig{
		Limit: rate, Window: window,
		OnStoreError: func(err error) { logger.Warn(name+" limit store failed", slog.Any("error", err)) },
	}))
	if err != nil {
		return nil, fmt.Errorf("limits: %w", err)
	}
	return countedLimit{limiter, name, metrics}, nil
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

// start starts the generator with node, or a node leased from the database
// when node is negative.
func (l *lazyIDs) start(ctx context.Context, node int64, db *cask.DB, logger *slog.Logger) error {
	var source ordo.NodeSource
	if node >= 0 {
		source = ordo.StaticNode(node)
	} else {
		// The lease lasts as long as the process, not the startup step.
		source = idgen.Leases{DB: db, Logger: logger}.Source(context.WithoutCancel(ctx))
	}
	g, err := ordo.NewGenerator(ctx, source, ordo.GeneratorConfig{})
	if err != nil {
		return fmt.Errorf("message IDs: %w", err)
	}
	logger.Info("message IDs", slog.Int64("node", g.Node()))
	l.g.Store(g)
	return nil
}

func (l *lazyIDs) stop(ctx context.Context) error {
	if g := l.g.Load(); g != nil {
		return g.Close(ctx)
	}
	return nil
}

// countedLimit counts a limit's decisions in resil.calls, as
// otelresil names them.
type countedLimit struct {
	limit   chats.Limiter
	name    string
	metrics *otelresil.Metrics
}

func (c countedLimit) Allow(ctx context.Context, key string) bool {
	ok := c.limit.Allow(ctx, key)
	var err error
	if !ok {
		err = resil.ErrLimited
	}
	_ = c.metrics.Count(ctx, c.name, err)
	return ok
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
