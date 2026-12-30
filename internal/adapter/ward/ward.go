// Package ward reads users' push tokens from ward, the platform's identity
// service, over its gRPC API with each app's secret key, and caches them.
package ward

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/luminyra/memo"
	"github.com/luminyra/trans/rpc"
	accessv1 "github.com/luminyra/ward/api/gen/go/ward/access/v1"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	wardsdk "github.com/luminyra/ward/sdk/go"
	"google.golang.org/grpc"
)

// Target is a push token of one of a user's open sessions: its session,
// provider (apns, apns_voip, fcm or wns), token and, for APNs, environment.
type Target = wardsdk.PushTarget

// Keys returns the secret key at ward of an app, empty for one that has none.
type Keys func(app string) (string, error)

// Client calls ward with the apps' secret keys, each call bounded by a timeout.
// It finds no tokens of an app without a key.
type Client struct {
	conn    *grpc.ClientConn // nil without an address of ward
	keys    Keys
	timeout time.Duration

	mu   sync.Mutex
	apps map[string]app
}

// app is the client of an app, with the key it was made with.
type app struct {
	key string
	*wardsdk.App
}

// Dial returns a client of the ward at address over a connection with opts, or
// one without ward when address is empty. It connects when first used, and asks
// for an app's key at each call.
func Dial(address string, insecure bool, opts rpc.ClientOptions, keys Keys, timeout time.Duration) (*Client, error) {
	c := &Client{keys: keys, timeout: timeout, apps: map[string]app{}}
	if address == "" {
		return c, nil
	}
	conn, err := rpc.DialTLS(address, insecure, opts)
	if err != nil {
		return nil, err
	}
	c.conn = conn
	return c, nil
}

// app returns the client of an app, nil for one without a secret key.
func (c *Client) app(id string) (*wardsdk.App, error) {
	if c.conn == nil {
		return nil, nil
	}
	key, err := c.keys(id)
	if err != nil || key == "" {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if a, ok := c.apps[id]; ok && a.key == key {
		return a.App, nil
	}
	cc := rpc.WithDefaultKey(c.conn, key)
	a := app{key: key, App: &wardsdk.App{ID: id, Users: userv1.NewUserServiceClient(cc), Access: accessv1.NewAccessServiceClient(cc)}}
	c.apps[id] = a
	return a.App, nil
}

func (c *Client) bound(ctx context.Context) (context.Context, context.CancelFunc) {
	if c.timeout > 0 {
		return context.WithTimeout(ctx, c.timeout)
	}
	return ctx, func() {}
}

// PushTargets lists the push tokens of a user's open sessions, and none for
// a user ward no longer has.
func (c *Client) PushTargets(ctx context.Context, app, user string) ([]Target, error) {
	a, err := c.app(app)
	if err != nil || a == nil {
		return nil, err
	}
	ctx, cancel := c.bound(ctx)
	defer cancel()
	return a.PushTargets(ctx, user)
}

// Unregister tells ward that a push service no longer takes a token, so
// that ward clears it from the session that holds it. A key that only reads may
// not: the token stays until its session ends, and each push finds it dead
// again.
func (c *Client) Unregister(ctx context.Context, app, provider, token string) error {
	a, err := c.app(app)
	if err != nil || a == nil {
		return err
	}
	if key, err := c.keys(app); err != nil || strings.HasPrefix(key, "rk_") {
		return err
	}
	ctx, cancel := c.bound(ctx)
	defer cancel()
	return a.UnregisterPushToken(ctx, provider, token)
}

// Close closes the connection to ward.
func (c *Client) Close() error {
	if c.conn == nil {
		return nil
	}
	return c.conn.Close()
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

// NewTargets caches up to capacity users' tokens from source for ttl. Forget
// drops an entry on every replica that shares bus, or on this one alone when
// bus is nil.
func NewTargets(source Source, capacity int, ttl time.Duration, bus memo.Broadcaster) (*Targets, error) {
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
