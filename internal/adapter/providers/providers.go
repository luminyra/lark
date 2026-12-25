// Package providers knows what the push settings of an app mean, and which
// addresses lark may send to: the settings are changed by operators while lark
// runs, who could otherwise have it call what only lark can reach.
package providers

import (
	"cmp"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/luminyra/beam"
	"github.com/luminyra/beam/platforms"
	"github.com/luminyra/conf/stored"
	"github.com/luminyra/lark/internal/application/settings"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/trans/client"
	"github.com/luminyra/veto"
)

var shape = stored.ShapeOf[platforms.Config]()

// timeout bounds a send.
const timeout = 30 * time.Second

// Providers implements settings.Providers, and opens push services.
type Providers struct {
	guard       *client.Guard
	http, http2 *http.Client
}

var _ settings.Providers = (*Providers)(nil)

// New returns the providers, which may be in the internal networks of allow.
func New(allow []netip.Prefix) (*Providers, error) {
	guard, err := client.NewGuard(client.GuardConfig{Allow: allow, MaxRedirects: -1})
	if err != nil {
		return nil, err
	}
	p := &Providers{guard: guard, http: guard.Client(nil)}
	p.http.Timeout = timeout
	// APNs speaks only HTTP/2.
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.Protocols = new(http.Protocols)
	base.Protocols.SetHTTP2(true)
	p.http2 = guard.Client(base)
	p.http2.Timeout = timeout
	return p, nil
}

// Shape says which settings there are, and which of them are secrets.
func (p *Providers) Shape() stored.Shape { return shape }

// address reports whether lark calls the URL that a setting holds.
func address(name string) bool {
	return strings.HasSuffix(name, ".endpoint") || strings.HasSuffix(name, ".token_url")
}

// SentTo returns the settings that say to which server a secret is sent: those
// of its own service, as apns.endpoint does of apns.key. FCM's credentials hold
// their own address of tokens, and are bound to none but the endpoint.
func (p *Providers) SentTo(secret string) []string {
	service, _, _ := strings.Cut(secret, ".")
	var out []string
	for x := range shape.All() {
		if strings.HasPrefix(x.Name, service+".") && address(x.Name) {
			out = append(out, x.Name)
		}
	}
	return out
}

// Check reports the first thing wrong with values, without showing any.
func (p *Providers) Check(values map[string]string) error {
	_, err := p.parse(values)
	return err
}

func (p *Providers) parse(values map[string]string) (platforms.Config, error) {
	var cfg platforms.Config
	if err := stored.Fill(&cfg, values); err != nil {
		if bad, ok := errors.AsType[*stored.Error](err); ok {
			return cfg, invalid(bad.Setting, bad.Message)
		}
		return cfg, invalid("settings", "cannot be read")
	}
	if !cfg.Configured() {
		return cfg, invalid("settings", "must set up one of apns, apns_sandbox, fcm and wns")
	}
	if err := cfg.Validate(); err != nil {
		if bad, ok := errors.AsType[*veto.Error](err); ok && len(bad.Violations) > 0 {
			return cfg, invalid(cmp.Or(bad.Violations[0].Field, "settings"), bad.Violations[0].Message)
		}
		return cfg, invalid("settings", "are not valid")
	}
	for x := range shape.All() {
		value := values[x.Name]
		if value == "" || !address(x.Name) {
			continue
		}
		u, err := url.Parse(value)
		if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
			return cfg, invalid(x.Name, "must be an http or https URL")
		}
		if u.User != nil {
			return cfg, invalid(x.Name, "must not hold a user name or a password: it is no secret")
		}
		if p.guard.CheckURL(u) != nil {
			return cfg, chat.InternalAddress(x.Name)
		}
	}
	return cfg, nil
}

func invalid(field, message string) error { return chat.Invalid(field, field+": "+message) }

// Open returns what sends with the services that values describe.
func (p *Providers) Open(values map[string]string) (*beam.Router, error) {
	cfg, err := p.parse(values)
	if err != nil {
		return nil, err
	}
	if cfg.APNs != nil {
		cfg.APNs.Client = p.http2
	}
	if cfg.APNsSandbox != nil {
		cfg.APNsSandbox.Client = p.http2
	}
	if cfg.FCM != nil {
		cfg.FCM.Client = p.http
	}
	if cfg.WNS != nil {
		cfg.WNS.Client = p.http
	}
	router, err := cfg.Router()
	if err != nil {
		// It may quote the settings.
		return nil, invalid("settings", "cannot be used by the push services")
	}
	return router, nil
}
