// Package ward reads users' push tokens from ward, the platform's
// identity service, with each app's secret key, and caches them.
package ward

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/luminyra/memo"
)

// Target is a push token of one of a user's open sessions.
type Target struct {
	SessionID string `json:"sessionId"`
	// Provider is apns, apns_voip, fcm or wns.
	Provider string `json:"provider"`
	Token    string `json:"token"`
	// Environment is sandbox or production for the APNs providers, and
	// empty for the others.
	Environment string `json:"environment,omitempty"`
}

// Client calls ward's backend API.
type Client struct {
	// URL is ward's base URL, such as https://auth.example.com.
	URL string
	// Keys are the secret keys of the apps, by app ID.
	Keys map[string]string
	// HTTP sends the requests. Nil means a client with a 10-second timeout.
	HTTP *http.Client
}

// ErrNoKey reports an app without a secret key.
var ErrNoKey = errors.New("ward: no secret key for the app")

var defaultClient = &http.Client{Timeout: 10 * time.Second}

func (c *Client) do(ctx context.Context, app, method, path string, body, out any) error {
	key := c.Keys[app]
	if key == "" {
		return fmt.Errorf("%w %q", ErrNoKey, app)
	}
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(c.URL, "/")+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := c.HTTP
	if client == nil {
		client = defaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("ward: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("ward: %w", err)
	}
	if resp.StatusCode/100 != 2 {
		return &StatusError{Status: resp.StatusCode, Body: string(bytes.TrimSpace(data))}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("ward: %w", err)
	}
	return nil
}

// StatusError is an answer of ward other than 2xx.
type StatusError struct {
	Status int
	Body   string
}

func (e *StatusError) Error() string { return fmt.Sprintf("ward: HTTP %d: %s", e.Status, e.Body) }

// PushTargets lists the push tokens of a user's open sessions.
func (c *Client) PushTargets(ctx context.Context, app, user string) ([]Target, error) {
	var out struct {
		PushTargets []Target `json:"pushTargets"`
	}
	err := c.do(ctx, app, http.MethodGet, "/v1/users/"+url.PathEscape(user)+"/pushTargets", nil, &out)
	var status *StatusError
	if errors.As(err, &status) && status.Status == http.StatusNotFound {
		// A user ward no longer has.
		return nil, nil
	}
	return out.PushTargets, err
}

// Unregister tells ward that a push service no longer takes a token, so
// that ward clears it from the session that holds it.
func (c *Client) Unregister(ctx context.Context, app, provider, token string) error {
	return c.do(ctx, app, http.MethodPost, "/v1/users:unregisterPushToken", map[string]string{"provider": provider, "token": token}, nil)
}

// Source lists users' push tokens, as *Client does.
type Source interface {
	PushTargets(ctx context.Context, app, user string) ([]Target, error)
}

// Targets caches the push tokens of users for a while. A token that a
// client registers with ward is used once its user's entry expires; ended
// sessions are dropped at once, through session.ended webhooks, on every
// replica through Announce.
type Targets struct {
	source Source
	cache  *memo.Cache[userKey, []Target]
	// Announce, when set, tells the other replicas to drop a user's
	// entry, as Forget does here.
	Announce func(app, user string)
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
	t := &Targets{source: source}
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
	})
	if err != nil {
		return nil, err
	}
	t.cache = cache
	return t, nil
}

// Get returns a user's push tokens.
func (t *Targets) Get(ctx context.Context, app, user string) ([]Target, error) {
	targets, _, err := t.cache.Get(ctx, userKey{app, user})
	return targets, err
}

// Forget drops a user's entry here and, through Announce, on the other
// replicas.
func (t *Targets) Forget(_ context.Context, app, user string) {
	t.Drop(app, user)
	if t.Announce != nil {
		t.Announce(app, user)
	}
}

// Drop drops a user's entry here.
func (t *Targets) Drop(app, user string) { t.cache.Delete(userKey{app, user}) }

// Close releases the cache.
func (t *Targets) Close() error { return t.cache.Close() }
