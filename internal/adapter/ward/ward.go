// Package ward reads users' push tokens from ward, the platform's identity
// service, over its gRPC API with each app's secret key, and caches them.
package ward

import (
	"context"
	"time"

	"github.com/luminyra/memo"
	"github.com/luminyra/trans/rpc"
	wardsdk "github.com/luminyra/ward/sdk"
)

// Target is a push token of one of a user's open sessions: its session,
// provider (apns, apns_voip, fcm or wns), token and, for APNs, environment.
type Target = wardsdk.PushTarget

// Client calls ward with the apps' secret keys, each call bounded by
// Timeout. A Client without ward, for apps without secret keys, finds no
// tokens.
type Client struct {
	ward    *wardsdk.Client // nil without secret keys
	timeout time.Duration
}

// Dial returns a client of the ward that cfg names over a connection with
// opts, or one without ward when cfg has no secret key. It connects when
// first used.
func Dial(cfg wardsdk.ClientConfig, opts rpc.ClientOptions, timeout time.Duration) (*Client, error) {
	c := &Client{timeout: timeout}
	if len(cfg.SecretKeys) == 0 {
		return c, nil
	}
	w, err := wardsdk.Connect(cfg, opts)
	if err != nil {
		return nil, err
	}
	c.ward = w
	return c, nil
}

func (c *Client) bound(ctx context.Context) (context.Context, context.CancelFunc) {
	if c.timeout > 0 {
		return context.WithTimeout(ctx, c.timeout)
	}
	return ctx, func() {}
}

// PushTargets lists the push tokens of a user's open sessions, and none for
// a user ward no longer has. An app without a secret key is an error
// matching wardsdk.ErrUnknownApp.
func (c *Client) PushTargets(ctx context.Context, app, user string) ([]Target, error) {
	if c.ward == nil {
		return nil, nil
	}
	ctx, cancel := c.bound(ctx)
	defer cancel()
	return c.ward.PushTargets(ctx, app, user)
}

// Unregister tells ward that a push service no longer takes a token, so
// that ward clears it from the session that holds it.
func (c *Client) Unregister(ctx context.Context, app, provider, token string) error {
	if c.ward == nil {
		return nil
	}
	ctx, cancel := c.bound(ctx)
	defer cancel()
	return c.ward.UnregisterPushToken(ctx, app, provider, token)
}

// Close closes the connection to ward.
func (c *Client) Close() error {
	if c.ward == nil {
		return nil
	}
	return c.ward.Close()
}

// Source lists users' push tokens, as *Client does.
type Source interface {
	PushTargets(ctx context.Context, app, user string) ([]Target, error)
}

// Targets caches the push tokens of users for a while, on this replica. A
// token that a client registers with ward is used once its user's entry
// expires, or at once when ward's session events make Forget drop it.
type Targets struct {
	cache *memo.Cache[userKey, []Target]
}

type userKey struct{ app, user string }

// Stats returns the counters of the cache, for otelmemo.
func (t *Targets) Stats() memo.Stats { return t.cache.Stats() }

// Len returns the number of users cached.
func (t *Targets) Len() int { return t.cache.Len() }

// Cost is always zero: the cache has no Weigher.
func (t *Targets) Cost() int64 { return t.cache.Cost() }

// NewTargets caches up to capacity users' tokens from source for ttl.
func NewTargets(source Source, capacity int, ttl time.Duration) (*Targets, error) {
	return SharedTargets(source, capacity, ttl, nil)
}

// SharedTargets broadcasts committed token changes to all replicas.
func SharedTargets(source Source, capacity int, ttl time.Duration, bus memo.Broadcaster) (*Targets, error) {
	var shared *memo.DistributedConfig[userKey, []Target]
	if bus != nil {
		shared = &memo.DistributedConfig[userKey, []Target]{
			Broadcaster: bus,
			Codec:       memo.Codec[userKey, []Target]{Key: func(k userKey) string { return k.app + "\x00" + k.user }},
		}
	}
	cache, err := memo.New(memo.Config[userKey, []Target]{
		Capacity: capacity, TTL: ttl, Jitter: 0.1,
		Loader: func(ctx context.Context, keys []userKey) (map[userKey][]Target, error) {
			out := make(map[userKey][]Target, len(keys))
			for _, k := range keys {
				targets, err := source.PushTargets(ctx, k.app, k.user)
				if err != nil {
					return out, err
				}
				out[k] = targets
			}
			return out, nil
		},
		Distributed: shared,
	})
	if err != nil {
		return nil, err
	}
	return &Targets{cache: cache}, nil
}

// Get returns a user's push tokens.
func (t *Targets) Get(ctx context.Context, app, user string) ([]Target, error) {
	targets, _, err := t.cache.Get(ctx, userKey{app, user})
	return targets, err
}

// Forget drops a user's entry on every replica.
func (t *Targets) Forget(ctx context.Context, app, user string) error {
	return t.cache.Invalidate(ctx, userKey{app, user})
}

// Close releases the cache.
func (t *Targets) Close() error { return t.cache.Close() }
