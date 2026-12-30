// Package lark assembles and runs the lark process: its configuration, its
// adapters and the servers, relays and workers that srv runs.
package lark

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/luminyra/cask"
	"github.com/luminyra/codec/toml"
	"github.com/luminyra/conf"
	"github.com/luminyra/conf/consul"
	discovery "github.com/luminyra/disc/consul"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/hail"
	"github.com/luminyra/lark/internal/adapter/delivery"
	"github.com/luminyra/lark/internal/application/settings"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/seal"
	"github.com/luminyra/seal/box"
	"github.com/luminyra/seal/pass"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/seal/workload"
	"github.com/luminyra/silo"
	"github.com/luminyra/sl"
	"github.com/luminyra/srv"
	"github.com/luminyra/veto"
)

// Config is the whole configuration. lark reloads it while it runs, but only
// the webhook secrets under ward.webhook take effect at once; a change to any
// other setting, tagged reload:"restart", is logged and waits for the next
// start.
//
// The apps that lark serves are not here: their rules, keys, push services and
// word lists are in the database, where operators change them while lark runs.
type Config struct {
	// Secrets are the keys that seal what lark keeps of others' secrets.
	Secrets  safe.Config     `toml:"secrets" env:"SECRETS" reload:"restart"`
	Auth     Auth            `toml:"auth" env:"AUTH" reload:"restart"`
	Ward     Ward            `toml:"ward" env:"WARD"`
	Database cask.PoolConfig `toml:"database" env:"DATABASE" reload:"restart"`
	NATS     NATS            `toml:"nats" env:"NATS" reload:"restart"`
	HTTP     HTTP            `toml:"http" env:"HTTP" reload:"restart"`
	GRPC     GRPC            `toml:"grpc" env:"GRPC" reload:"restart"`
	Internal Internal        `toml:"internal" env:"INTERNAL" reload:"restart"`
	Delivery Delivery        `toml:"delivery" env:"DELIVERY" reload:"restart"`
	Push     Push            `toml:"push" env:"PUSH" reload:"restart"`
	Events   Events          `toml:"events" env:"EVENTS" reload:"restart"`
	Groups   Groups          `toml:"groups" env:"GROUPS" reload:"restart"`
	Messages Messages        `toml:"messages" env:"MESSAGES" reload:"restart"`
	// Attributes limit the attributes of conversations.
	Attributes Attributes `toml:"attributes" env:"ATTRIBUTES" reload:"restart"`
	// Streams are messages that their senders write a piece at a time.
	Streams Streams `toml:"streams" env:"STREAMS" reload:"restart"`
	// Search finds messages by their words.
	Search Search `toml:"search" env:"SEARCH" reload:"restart"`
	// Console serves the API of lark's web console to its operators.
	Console Console `toml:"console" env:"CONSOLE" reload:"restart"`
	Limits  Limits  `toml:"limits" env:"LIMITS" reload:"restart"`
	Uploads Uploads `toml:"uploads" env:"UPLOADS" reload:"restart"`
	// Storage is the bucket of attachments. Without it, uploads are off.
	Storage   *silo.Config     `toml:"storage" reload:"restart"`
	Sync      Sync             `toml:"sync" env:"SYNC" reload:"restart"`
	Users     Users            `toml:"users" env:"USERS" reload:"restart"`
	IDs       IDs              `toml:"ids" env:"IDS" reload:"restart"`
	Log       sl.Config        `toml:"log" env:"LOG" reload:"restart"`
	Telemetry telemetry.Config `toml:"telemetry" env:"TELEMETRY" reload:"restart"`
	Lifecycle srv.Config       `toml:"lifecycle" env:"LIFECYCLE" reload:"restart"`
	// Discovery registers lark's gRPC address in Consul while it is ready,
	// and resolves a disc:///ward address.
	Discovery discovery.ServiceConfig `toml:"discovery" env:"DISCOVERY" reload:"restart"`
	// Identity is lark's identity among the platform's services: both
	// listeners serve mutual TLS with it, and lark calls ward with it.
	Identity workload.Config `toml:"identity" env:"IDENTITY" reload:"restart"`
}

// Scheme begins the secrets that lark sealed.
const Scheme = "lenc1"

// keyring returns the keys of Secrets, for lark's secrets alone.
func (c *Config) keyring() (*safe.Keyring, error) {
	ring, err := c.Secrets.Keyring()
	if err != nil {
		return nil, fmt.Errorf("secrets.%w", err)
	}
	return ring.WithScheme(Scheme), nil
}

// Auth says who may call lark: users with ward's access tokens, and the
// callers that a gateway in front, quay over HTTP or pier over NATS, vouches
// for in signed Identity-* headers.
type Auth struct {
	// Issuer is ward's issuer setting. ward's keys are read from
	// <issuer>/.well-known/jwks.json, unless JWKSURL says otherwise.
	Issuer string `toml:"issuer" env:"ISSUER" required:"true"`
	// JWKSURL, when set, is where lark fetches ward's keys instead, such as
	// ward's internal address, http://ward:8080/.well-known/jwks.json.
	JWKSURL string          `toml:"jwks_url" env:"JWKS_URL"`
	JWKS    seal.JWKSConfig `toml:"jwks" env:"JWKS"`
	Leeway  time.Duration   `toml:"leeway" env:"LEEWAY" default:"30s"`
	// GatewaySecrets are the secrets with which quay and pier sign the
	// Identity-* headers, each base64 of at least 32 bytes. A request that
	// carries a signature is taken as the gateway says. Several allow
	// rotation. Empty accepts access tokens over HTTP and gRPC alone, and
	// takes pier's unsigned headers as they come.
	GatewaySecrets []string `toml:"gateway_secrets" env:"GATEWAY_SECRETS" secret:"true"`
}

// Ward is where lark reads push tokens and hears of users and sessions.
type Ward struct {
	// TokenTTL is ward's tokens.access_ttl: for so long lark remembers what
	// ward ended, and refuses the tokens from before.
	TokenTTL time.Duration `toml:"token_ttl" env:"TOKEN_TTL" default:"15m" reload:"restart"`
	// Address is ward's gRPC address, host:port, or disc:///ward with
	// discovery.enabled. Without it lark reads no push tokens, and sends no
	// notifications.
	Address string `toml:"address" env:"ADDRESS" reload:"restart"`
	// Insecure calls ward without TLS, inside a private network only. It
	// cannot go with identity.enabled.
	Insecure bool          `toml:"insecure" env:"INSECURE" reload:"restart"`
	Timeout  time.Duration `toml:"timeout" env:"TIMEOUT" default:"5s" reload:"restart"`
	// TargetsTTL is how long a user's push tokens are cached. ward's
	// session events drop a user's entry at once; without them, a token a
	// device registers is used after at most this long.
	TargetsTTL time.Duration `toml:"targets_ttl" env:"TARGETS_TTL" default:"1m" reload:"restart"`
	// TargetsCapacity bounds the users whose tokens are cached.
	TargetsCapacity int `toml:"targets_capacity" env:"TARGETS_CAPACITY" default:"100000" reload:"restart"`
	// Events are ward's events over NATS JetStream.
	Events WardEvents `toml:"events" env:"EVENTS" reload:"restart"`
	// Webhook receives ward's webhooks on the internal listener.
	Webhook Webhook `toml:"webhook" env:"WEBHOOK"`
}

// WardEvents reads the events that ward publishes to NATS JetStream, with
// its nats setting, on the NATS that lark uses.
type WardEvents struct {
	// Disabled turns them off, for a ward that does not publish to this
	// NATS; use webhooks then.
	Disabled bool `toml:"disabled" env:"DISABLED"`
	// Stream is ward's stream.
	Stream string `toml:"stream" env:"STREAM" default:"WARD_EVENTS"`
	// SubjectPrefix is ward's nats.subject_prefix.
	SubjectPrefix string `toml:"subject_prefix" env:"SUBJECT_PREFIX" default:"ward.events"`
	// Group names the shared user durable. The new-only session durable
	// adds the suffix -sessions-v2, and each replica's own -ended-<replica>.
	Group string `toml:"group" env:"GROUP" default:"lark"`
	// Replica names this process among lark's replicas. Empty is POD_NAME, or
	// the name of the host.
	Replica string `toml:"replica" env:"REPLICA"`
}

// Webhook receives ward's webhooks, for deployments where ward does not
// publish to lark's NATS. A webhook invalidates cached push tokens locally
// and broadcasts the key to the other replicas.
type Webhook struct {
	// Path is where ward posts, on the internal listener.
	Path string `toml:"path" env:"PATH" default:"/hooks/ward" reload:"restart"`
	// Secrets are the whsec_ secrets of webhooks that take the events of
	// every app lark serves. Secrets and AppSecrets reload at once.
	Secrets []string `toml:"secrets" env:"SECRETS" secret:"true"`
	// AppSecrets are the whsec_ secrets of each app's own webhooks, by app
	// ID.
	AppSecrets map[string][]string `toml:"app_secrets" secret:"true"`
}

// Configured reports whether a secret is set, which turns the webhook on.
func (w Webhook) Configured() bool {
	if len(w.Secrets) > 0 {
		return true
	}
	for _, s := range w.AppSecrets {
		if len(s) > 0 {
			return true
		}
	}
	return false
}

// NATS carries requests from pier, frames to pier's nodes, routes, rate
// limits and, with ward.events, ward's events.
type NATS struct {
	URL       string `toml:"url" env:"URL" default:"nats://127.0.0.1:4222" secret:"true"`
	CredsFile string `toml:"creds_file" env:"CREDS_FILE"`
	// RPCPrefix and Subject make the subject of lark's requests,
	// <rpc_prefix>.<subject>, as pier's service 1 names it.
	RPCPrefix string `toml:"rpc_prefix" env:"RPC_PREFIX" default:"im.rpc"` // pier.DefaultRPCPrefix
	Subject   string `toml:"subject" env:"SUBJECT" default:"chat"`
	// Queue is the queue group of lark's replicas.
	Queue string `toml:"queue" env:"QUEUE" default:"lark"`
	// Concurrency bounds the requests a replica answers at once.
	Concurrency int `toml:"concurrency" env:"CONCURRENCY" default:"64"`
	// PushPrefix comes before pier's node IDs, as in pier.
	PushPrefix string `toml:"push_prefix" env:"PUSH_PREFIX" default:"im.push"` // pier.DefaultPushPrefix
	// RoutesBucket is pier's routes bucket.
	RoutesBucket string `toml:"routes_bucket" env:"ROUTES_BUCKET" default:"moor_routes"` // pier.DefaultRoutesBucket
}

// HTTP serves the HTTP/JSON API.
type HTTP struct {
	Addr string `toml:"addr" env:"ADDR" default:":8080"`
	// BodyTimeout bounds how long a request may take to send its body.
	BodyTimeout time.Duration `toml:"body_timeout" env:"BODY_TIMEOUT" default:"10s"`
	// TrustedProxies are the proxies whose X-Forwarded-For is believed.
	TrustedProxies []netip.Prefix `toml:"trusted_proxies" env:"TRUSTED_PROXIES"`
}

// GRPC serves the gRPC API.
type GRPC struct {
	Addr string `toml:"addr" env:"ADDR" default:":9090"`
}

// Internal serves /metrics, /livez, /readyz and ward's webhooks, which
// clients must not reach.
type Internal struct {
	Addr     string `toml:"addr" env:"ADDR" default:":9100"`
	Disabled bool   `toml:"disabled" env:"DISABLED"`
}

// Delivery tunes the relay of frames to connected devices.
type Delivery struct {
	// FullPushLimit is the largest group whose members get each message in
	// full; the members of larger ones get the new max_seq and pull. Read
	// receipts and typing notices stop above it too.
	FullPushLimit int `toml:"full_push_limit" env:"FULL_PUSH_LIMIT" default:"200"`
	// Interval is how often the relay looks for committed events. The
	// replica that commits an event wakes its relay at once, so this
	// bounds the delay of events that other replicas committed.
	Interval  time.Duration `toml:"interval" env:"INTERVAL" default:"200ms"`
	BatchSize int           `toml:"batch_size" env:"BATCH_SIZE" default:"200"`
	// Concurrency is how many conversations' lanes the relay forwards at
	// once, each taking a database connection.
	Concurrency int `toml:"concurrency" env:"CONCURRENCY" default:"4"`
	// Retention is how long relayed events are kept.
	Retention time.Duration `toml:"retention" env:"RETENTION" default:"1h"`
}

// Push tunes push notifications.
type Push struct {
	// Interval is how often the relay looks for staged notifications,
	// and for retries that came due. The replica that stages a
	// notification wakes its relay at once.
	Interval  time.Duration `toml:"interval" env:"INTERVAL" default:"500ms"`
	BatchSize int           `toml:"batch_size" env:"BATCH_SIZE" default:"100"`
	// Concurrency is how many lanes the relay sends at once, each taking
	// a database connection.
	Concurrency int           `toml:"concurrency" env:"CONCURRENCY" default:"4"`
	Retention   time.Duration `toml:"retention" env:"RETENTION" default:"1h"`
	// AllowNetworks are the internal networks that a push service which
	// operators set up may be in, such as that of a proxy. lark calls only
	// public addresses otherwise.
	AllowNetworks []netip.Prefix `toml:"allow_networks" env:"ALLOW_NETWORKS"`
	// TTL is how long push services keep a notification for an offline
	// device.
	TTL time.Duration `toml:"ttl" env:"TTL" default:"24h"`
	// MaxAttempts bounds the sends of one notification to one token.
	MaxAttempts int            `toml:"max_attempts" env:"MAX_ATTEMPTS" default:"5"`
	Texts       delivery.Texts `toml:"texts" env:"TEXTS"`
	// MaxWait is how long after its message a notification may wait while the
	// push settings of its app cannot be used. One that is older is dropped.
	MaxWait time.Duration `toml:"max_wait" env:"MAX_WAIT" default:"1h"`
}

// Events publishes what happens in conversations to NATS JetStream, for
// other backends: messages sent, edited, recalled and reacted to, members added,
// removed and given roles, and conversations created, updated and
// disbanded, as github.com/luminyra/lark/event describes them. Each is
// staged in the events outbox with the change it tells of and published
// once that commits, at least once, in commit order per conversation.
type Events struct {
	// Enabled turns them on.
	Enabled bool `toml:"enabled" env:"ENABLED"`
	// SubjectPrefix comes before the app and the type in each subject:
	// <subject_prefix>.<app>.<type>.
	SubjectPrefix string `toml:"subject_prefix" env:"SUBJECT_PREFIX" default:"lark.events"`
	// Stream is the JetStream stream of the events, which lark creates over
	// <subject_prefix>.> when it is missing. An existing stream is left as
	// it is.
	Stream string `toml:"stream" env:"STREAM" default:"LARK_EVENTS"`
	// MaxAge is how long a stream that lark creates keeps an event.
	MaxAge time.Duration `toml:"max_age" env:"MAX_AGE" default:"168h"`
	// IncludeContent puts what messages say in message.created, the new text
	// in message.edited, and the emoji in the events of reactions. Off, receivers get everything else and read
	// the content from lark's API.
	IncludeContent bool `toml:"include_content" env:"INCLUDE_CONTENT" default:"true"`
	// Interval is how often the relay looks for committed events. The
	// replica that commits an event wakes its relay at once.
	Interval time.Duration `toml:"interval" env:"INTERVAL" default:"1s"`
	// Concurrency is how many conversations' lanes the relay publishes at
	// once, each taking a database connection.
	Concurrency int `toml:"concurrency" env:"CONCURRENCY" default:"2"`
	// Retention is how long published events stay in the outbox.
	Retention time.Duration `toml:"retention" env:"RETENTION" default:"1h"`
}

// relays returns the database connections that the outbox relays may hold
// at once.
func (c *Config) relays() int {
	n := c.Delivery.Concurrency + c.Push.Concurrency
	if c.Events.Enabled {
		n += c.Events.Concurrency
	}
	return n
}

// Groups tunes groups.
type Groups struct {
	// ClientIDRetention is how long lark remembers the client_group_id of a
	// group after it was disbanded, and so refuses to make the group again.
	ClientIDRetention time.Duration `toml:"client_id_retention" env:"CLIENT_ID_RETENTION" default:"720h"`
}

// Messages limits messages.
type Messages struct {
	MaxTextBytes   int `toml:"max_text_bytes" env:"MAX_TEXT_BYTES" default:"16384"`
	MaxCustomBytes int `toml:"max_custom_bytes" env:"MAX_CUSTOM_BYTES" default:"32768"`
	// MaxMentions bounds the users one message mentions.
	MaxMentions int `toml:"max_mentions" env:"MAX_MENTIONS" default:"50"`
	// TypingTTL is how long a typing notice lasts.
	TypingTTL time.Duration `toml:"typing_ttl" env:"TYPING_TTL" default:"6s"`
}

// Attributes limit the key/value metadata that apps' backends keep on
// conversations.
type Attributes struct {
	// MaxCount bounds the attributes of a conversation.
	MaxCount int `toml:"max_count" env:"MAX_COUNT" default:"16"`
	// MaxKeyBytes and MaxValueBytes bound each key and value.
	MaxKeyBytes   int `toml:"max_key_bytes" env:"MAX_KEY_BYTES" default:"64"`
	MaxValueBytes int `toml:"max_value_bytes" env:"MAX_VALUE_BYTES" default:"512"`
}

// Streams tune messages that their senders write a piece at a time.
type Streams struct {
	// IdleTimeout is how long a stream stays active after its last start
	// or append; then lark ends it as expired and tells the members.
	IdleTimeout time.Duration `toml:"idle_timeout" env:"IDLE_TIMEOUT" default:"1m"`
	// Sweep is how often each replica looks for streams past their
	// expiry.
	Sweep time.Duration `toml:"sweep" env:"SWEEP" default:"5s"`
	// Retention is how long an ended stream stays readable with GetStream,
	// and retries of its operations answer as before.
	Retention time.Duration `toml:"retention" env:"RETENTION" default:"1h"`
	// MaxActive bounds the active streams of one sender in one
	// conversation.
	MaxActive int `toml:"max_active" env:"MAX_ACTIVE" default:"4"`
	// AppendRate is how many appends a user may make per append_window,
	// across replicas. Zero turns the limit off. Starting a stream counts
	// as a send, against limits.send_rate.
	AppendRate   int           `toml:"append_rate" env:"APPEND_RATE" default:"100"`
	AppendWindow time.Duration `toml:"append_window" env:"APPEND_WINDOW" default:"10s"`
}

// Search indexes the words of messages in the database, so that users can
// search the messages they may read.
type Search struct {
	// Enabled turns searches on, and the indexing of messages as they are
	// written. Off, messages are not indexed and searches are refused.
	Enabled bool `toml:"enabled" env:"ENABLED"`
	// Timeout is how long one search may take.
	Timeout time.Duration `toml:"timeout" env:"TIMEOUT" default:"3s"`
	// Interval is how often each replica looks for messages that are not
	// indexed, such as those from before search was on, and indexes them
	// batch_size at a time.
	Interval  time.Duration `toml:"interval" env:"INTERVAL" default:"10s"`
	BatchSize int           `toml:"batch_size" env:"BATCH_SIZE" default:"200"`
}

// Console says who may call lark.admin.v1.AdminService through Deck.
type Console struct {
	// App is the ward app that operators sign in to, whose access tokens
	// the service takes. Empty, lark does not serve it.
	App string `toml:"app" env:"APP"`
	// AdminRoles are the roles in that app that let someone read, act on
	// groups and members, and settle and open reports; SettingsRoles those
	// that let them change which apps lark serves and how, and make keys for
	// their backends; and ViewerRoles those that only let them read. Neither
	// of the first two includes the other.
	AdminRoles    []string `toml:"admin_roles" env:"ADMIN_ROLES" default:"lark.admin"`
	SettingsRoles []string `toml:"settings_roles" env:"SETTINGS_ROLES" default:"lark.settings"`
	ViewerRoles   []string `toml:"viewer_roles" env:"VIEWER_ROLES" default:"lark.viewer"`
	// CORSOrigins are the origins that the console is served from, such as
	// https://console.example.com. Pages of others cannot call the
	// service.
	CORSOrigins []string `toml:"cors_origins" env:"CORS_ORIGINS"`
	// AuditRetention is how long the audit log is kept.
	AuditRetention time.Duration `toml:"audit_retention" env:"AUDIT_RETENTION" default:"8760h"`
}

// Limits limit each user.
type Limits struct {
	// SendRate is how many messages, edits, recalls and reactions a user may
	// send per send_window, across replicas. Zero turns the limit off.
	SendRate   int           `toml:"send_rate" env:"SEND_RATE" default:"20"`
	SendWindow time.Duration `toml:"send_window" env:"SEND_WINDOW" default:"10s"`
	// TypingRate is how many typing notices a user may send per
	// typing_window, across replicas; lark drops the rest. Zero turns the
	// limit off.
	TypingRate   int           `toml:"typing_rate" env:"TYPING_RATE" default:"30"`
	TypingWindow time.Duration `toml:"typing_window" env:"TYPING_WINDOW" default:"10s"`
	// SearchRate is how many searches a user may make per search_window,
	// across replicas. Zero turns the limit off.
	SearchRate   int           `toml:"search_rate" env:"SEARCH_RATE" default:"30"`
	SearchWindow time.Duration `toml:"search_window" env:"SEARCH_WINDOW" default:"10s"`
	// ReportRate is how many reports a user may make per report_window,
	// across replicas. Zero turns the limit off.
	ReportRate   int           `toml:"report_rate" env:"REPORT_RATE" default:"10"`
	ReportWindow time.Duration `toml:"report_window" env:"REPORT_WINDOW" default:"1m"`
	// Stream is the JetStream stream that counts sends.
	Stream string `toml:"stream" env:"STREAM" default:"lark_limits"`
}

// Uploads limits attachments by kind.
type Uploads struct {
	Image Upload `toml:"image" env:"IMAGE"`
	File  Upload `toml:"file" env:"FILE"`
	Audio Upload `toml:"audio" env:"AUDIO"`
	Video Upload `toml:"video" env:"VIDEO"`
	// DailyCount and DailyBytes are how many uploads each user may announce a
	// day, in UTC, and of how many bytes. Zero is no limit.
	DailyCount int64 `toml:"daily_count" env:"DAILY_COUNT" default:"300"`
	DailyBytes int64 `toml:"daily_bytes" env:"DAILY_BYTES" default:"1073741824"`
	// UploadTTL and DownloadTTL are how long presigned URLs last.
	UploadTTL   time.Duration `toml:"upload_ttl" env:"UPLOAD_TTL" default:"15m"`
	DownloadTTL time.Duration `toml:"download_ttl" env:"DOWNLOAD_TTL" default:"1h"`
}

// Upload limits the attachments of one kind. Zero max_size takes the
// kind's default: 20 MiB for images and audio, 100 MiB for files and 200
// MiB for videos.
type Upload struct {
	MaxSize int64 `toml:"max_size" env:"MAX_SIZE"`
	// ContentTypes are media type patterns, such as image/*. Empty takes
	// the kind's default: image/*, audio/* or video/*, and any for files.
	// Types that can run script in a browser are refused in any case.
	ContentTypes []string `toml:"content_types" env:"CONTENT_TYPES"`
}

// Sync tunes syncing.
type Sync struct {
	// Margin is how far before a cursor's time conversations are read
	// again, to see writes that committed late. It must exceed the longest
	// transaction.
	Margin time.Duration `toml:"margin" env:"MARGIN" default:"1m"`
	// Retention is how long change logs are kept; an older cursor
	// expires.
	Retention time.Duration `toml:"retention" env:"RETENTION" default:"720h"`
	// Housekeeping is how often old change log entries, and the rest that
	// lark keeps for a time only, are deleted.
	Housekeeping time.Duration `toml:"housekeeping" env:"HOUSEKEEPING" default:"1h"`
}

// Users says what happens to deleted users.
type Users struct {
	// OnDelete is remove, which takes a deleted user out of their
	// conversations and leaves their messages, or anonymize, which also
	// removes their ID from those messages.
	OnDelete string `toml:"on_delete" env:"ON_DELETE" default:"remove"`
	// MachinePrefixes start the IDs of members that are machines, not
	// people, such as AI agents: they get no push notifications and lark
	// never asks ward for their push tokens. machine_ is how ward names its
	// machines; add the prefixes of IDs your backend gives agents that are
	// not ward's, such as agent:.
	MachinePrefixes []string `toml:"machine_prefixes" env:"MACHINE_PREFIXES" default:"machine_"`
}

// IDs configures message IDs.
type IDs struct {
	// Node is this replica's node ID, 0 to 1023, which no other replica
	// may use. -1 leases a free one from the database.
	Node int64 `toml:"node" env:"NODE" default:"-1"`
}

// Decode decodes a TOML document strictly.
func Decode(data []byte, v any) error { return toml.Unmarshal(data, v) }

// Program returns how lark loads its configuration: from a Consul key when
// LARK_CONSUL_KEY is set, then the file that -config or LARK_CONFIG names,
// then LARK_ variables; and the triggers that reload it besides SIGHUP.
func Program(lookup func(string) (string, bool)) (conf.Program, []conf.Trigger) {
	program := conf.Program{Name: "lark", Decode: Decode, Keys: "toml", Env: true, Lookup: lookup}
	return consul.WithKVFromEnv(program)
}

// Load reads and validates the configuration once, for lark check.
func Load(args []string, lookup func(string) (string, bool), out io.Writer) (Config, error) {
	program, _ := Program(lookup)
	program.Output = out
	cfg, err := program.Load[Config](args)
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		return cfg, srv.UsageError(err)
	}
	return cfg, err
}

// WatchConfig loads the configuration and returns it live: it reloads on
// SIGHUP and when the Consul key changes, once Run runs.
func WatchConfig(args []string, lookup func(string) (string, bool), out io.Writer) (*conf.Live[Config], error) {
	program, triggers := Program(lookup)
	program.Output = out
	live, err := program.Watch[Config](args, append(triggers, conf.Signal(syscall.SIGHUP))...)
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		return nil, srv.UsageError(err)
	}
	return live, err
}

// checkTarget checks the address of a service that lark calls: host:port, or
// a disc:/// name when discovery resolves it.
func checkTarget(p *veto.Collector, field, addr string, discovered bool) {
	name, ok := strings.CutPrefix(addr, "disc:///")
	switch {
	case !ok:
		checkAddress(p, field, addr)
	case !discovered:
		p.Addf(field, "disc:/// needs discovery.enabled")
	case name == "" || strings.ContainsAny(name, "/?#"):
		p.Addf(field, "must be disc:/// and a service name")
	}
}

func checkAddress(p *veto.Collector, field, addr string) {
	if _, _, err := net.SplitHostPort(addr); err != nil {
		p.Addf(field, "must be host:port")
	}
}

// checkRate checks a rate limit, which zero turns off, and its window.
func checkRate(p *veto.Collector, name string, rate int, window time.Duration) {
	if rate < 0 || rate > 0 && window <= 0 {
		p.Addf(name+"_rate", "must not be negative, with a positive %s_window", name)
	}
}

func at(list string, i int) string { return list + "[" + strconv.Itoa(i) + "]" }

// Validate reports every invalid setting at once, as a *veto.Error: each
// section's own, and then those that contradict another section. The
// sections' methods are unexported, since conf would call exported ones too.
func (c *Config) Validate() error {
	var p veto.Collector
	if _, err := c.keyring(); err != nil {
		p.Addf("", "%s; lark keygen makes a key", err)
	}
	p.Check("database", c.Database.Validate())
	p.Check("", veto.Field("nats.url", c.NATS.URL, veto.Required, dovenats.CheckURL))
	checkAddress(&p, "http.addr", c.HTTP.Addr)
	checkAddress(&p, "grpc.addr", c.GRPC.Addr)
	if !c.Internal.Disabled {
		checkAddress(&p, "internal.addr", c.Internal.Addr)
	}
	p.Check("auth", c.Auth.validate())
	p.Check("ward", c.Ward.validate())
	if c.Delivery.FullPushLimit < 1 {
		p.Addf("delivery.full_push_limit", "must be positive")
	}
	if c.Delivery.Interval <= 0 || c.Push.Interval <= 0 {
		p.Addf("delivery.interval", "delivery.interval and push.interval must be positive")
	}
	if c.Push.MaxWait <= 0 {
		p.Addf("push.max_wait", "must be positive")
	}
	p.Check("events", c.Events.validate())
	if c.Groups.ClientIDRetention <= 0 {
		p.Addf("groups.client_id_retention", "must be positive")
	}
	p.Check("messages", c.Messages.validate())
	p.Check("attributes", c.Attributes.validate())
	p.Check("streams", c.Streams.validate())
	p.Check("search", c.Search.validate())
	p.Check("console", c.Console.validate())
	p.Check("limits", c.Limits.validate())
	if c.Uploads.DailyCount < 0 || c.Uploads.DailyBytes < 0 {
		p.Addf("uploads", "daily_count and daily_bytes must not be negative")
	}
	if c.Storage != nil {
		p.Check("storage", c.Storage.Validate())
	}
	if c.Sync.Margin <= 0 || c.Sync.Retention <= c.Sync.Margin || c.Sync.Housekeeping <= 0 {
		p.Addf("sync", "margin, retention and housekeeping must be positive, with retention above margin")
	}
	p.Check("users", c.Users.validate())
	if c.IDs.Node < -1 || c.IDs.Node > 1023 {
		p.Addf("ids.node", "must be -1 or 0 to 1023")
	}
	c.validateRelations(&p)
	return p.Err()
}

// validateRelations reports the settings that need another section's.
func (c *Config) validateRelations(p *veto.Collector) {
	if c.Ward.Address != "" {
		checkTarget(p, "ward.address", c.Ward.Address, c.Discovery.Enabled)
	}
	if c.Identity.Enabled && c.Ward.Insecure {
		p.Addf("ward.insecure", "must be off with identity.enabled, which calls ward with mutual TLS")
	}
	if c.Ward.Webhook.Configured() && c.Internal.Disabled {
		p.Addf("ward.webhook", "is served on the internal listener, which is disabled")
	}
	if c.Delivery.Concurrency < 1 || c.Push.Concurrency < 1 {
		p.Addf("delivery.concurrency", "delivery.concurrency and push.concurrency must be positive")
	} else if open := cmp.Or(c.Database.MaxOpenConns, 20); open > 0 && open <= c.relays() {
		p.Addf("database.max_open_conns", "must be above delivery.concurrency, push.concurrency and, with events, events.concurrency together, which the relays may hold at once")
	}
}

func (a Auth) validate() error {
	var p veto.Collector
	if httpURL(a.Issuer) == nil {
		p.Addf("issuer", "must be ward's public URL, such as https://auth.example.com")
	}
	if a.JWKSURL != "" {
		if u := httpURL(a.JWKSURL); u == nil {
			p.Addf("jwks_url", "must be an http or https URL")
		} else if u.Scheme == "http" && !a.JWKS.AllowHTTP && !veto.Loopback(u.Hostname()) {
			p.Addf("jwks_url", "must be https, or set auth.jwks.allow_http")
		}
	}
	p.Check("jwks", a.JWKS.Validate())
	if a.Leeway < 0 {
		p.Addf("leeway", "must not be negative")
	}
	for i, s := range a.GatewaySecrets {
		if b, err := box.DecodeBase64(s); err != nil || len(b) < pass.MinSecretSize {
			p.Addf(at("gateway_secrets", i), "must be base64 of at least %d bytes", pass.MinSecretSize)
		}
	}
	return p.Err()
}

func (w Ward) validate() error {
	var p veto.Collector
	if w.Timeout <= 0 {
		p.Addf("timeout", "must be positive")
	}
	if w.TargetsTTL <= 0 || w.TargetsCapacity < 1 {
		p.Addf("targets_ttl", "targets_ttl and targets_capacity must be positive")
	}
	if e := w.Events; !e.Disabled {
		if !validToken(e.Stream) {
			p.Addf("events.stream", "must be a stream name without '.', '*', '>' or spaces")
		}
		if !validSubject(e.SubjectPrefix) {
			p.Addf("events.subject_prefix", "must be a NATS subject without wildcards")
		}
		if !validToken(e.Group) {
			p.Addf("events.group", "must be a name without '.', '*', '>' or spaces")
		}
	}
	p.Check("webhook", w.Webhook.validate())
	return p.Err()
}

func (w Webhook) validate() error {
	var p veto.Collector
	if !strings.HasPrefix(w.Path, "/") {
		p.Addf("path", "must start with /")
	}
	check := func(field string, secrets []string) {
		for i, s := range secrets {
			if _, err := hail.ParseSecret(s); err != nil {
				p.Addf(at(field, i), "must be a webhook secret (whsec_...)")
			}
		}
	}
	check("secrets", w.Secrets)
	for app, secrets := range w.AppSecrets {
		check("app_secrets."+app, secrets)
	}
	return p.Err()
}

func (e Events) validate() error {
	if !e.Enabled {
		return nil
	}
	var p veto.Collector
	if !validSubject(e.SubjectPrefix) {
		p.Addf("subject_prefix", "must be a NATS subject without wildcards")
	}
	if !validToken(e.Stream) {
		p.Addf("stream", "must be a stream name without '.', '*', '>' or spaces")
	}
	if e.MaxAge < 0 {
		p.Addf("max_age", "must not be negative")
	}
	if e.Interval <= 0 || e.Concurrency < 1 {
		p.Addf("interval", "interval and concurrency must be positive")
	}
	return p.Err()
}

func (m Messages) validate() error {
	var p veto.Collector
	if m.MaxTextBytes < 1 || m.MaxCustomBytes < 1 {
		p.Addf("max_text_bytes", "max_text_bytes and max_custom_bytes must be positive")
	}
	if m.MaxMentions < 1 {
		p.Addf("max_mentions", "must be positive")
	}
	return p.Err()
}

func (a Attributes) validate() error {
	return veto.When(a.MaxCount < 1 || a.MaxKeyBytes < 1 || a.MaxValueBytes < 1,
		veto.Fail("INVALID", "max_count, max_key_bytes and max_value_bytes must be positive"))
}

func (s Streams) validate() error {
	var p veto.Collector
	if s.IdleTimeout <= 0 || s.Sweep <= 0 || s.Retention <= 0 || s.MaxActive < 1 {
		p.Addf("", "idle_timeout, sweep, retention and max_active must be positive")
	}
	checkRate(&p, "append", s.AppendRate, s.AppendWindow)
	return p.Err()
}

func (s Search) validate() error {
	if !s.Enabled {
		return nil
	}
	var p veto.Collector
	if s.Timeout <= 0 || s.Interval <= 0 {
		p.Addf("timeout", "timeout and interval must be positive")
	}
	if s.BatchSize < 1 || s.BatchSize > 1000 {
		p.Addf("batch_size", "must be 1 to 1000")
	}
	return p.Err()
}

func (k Console) validate() error {
	var p veto.Collector
	if k.App == "" {
		if len(k.CORSOrigins) > 0 {
			p.Addf("app", "must name the console's ward app for cors_origins to mean anything")
		}
		return p.Err()
	}
	if !settings.ValidAppID(k.App) {
		p.Addf("app", "must be an app ID without slashes or spaces")
	}
	for field, roles := range map[string][]string{"admin_roles": k.AdminRoles, "settings_roles": k.SettingsRoles, "viewer_roles": k.ViewerRoles} {
		for i, r := range roles {
			if strings.TrimSpace(r) == "" {
				p.Addf(at(field, i), "must name a role")
			}
		}
	}
	if len(k.AdminRoles)+len(k.SettingsRoles)+len(k.ViewerRoles) == 0 {
		p.Addf("admin_roles", "must name a role, or no one could sign in")
	}
	for i, o := range k.CORSOrigins {
		if u := httpURL(o); u == nil || strings.Contains(u.Host, "*") || u.Scheme+"://"+u.Host != o || strings.ToLower(o) != o {
			p.Addf(at("cors_origins", i), "must be an origin such as https://lark-console.example.com, without a path or wildcard")
		}
	}
	if k.AuditRetention <= 0 {
		p.Addf("audit_retention", "must be positive")
	}
	return p.Err()
}

func (l Limits) validate() error {
	var p veto.Collector
	checkRate(&p, "send", l.SendRate, l.SendWindow)
	checkRate(&p, "typing", l.TypingRate, l.TypingWindow)
	checkRate(&p, "search", l.SearchRate, l.SearchWindow)
	checkRate(&p, "report", l.ReportRate, l.ReportWindow)
	return p.Err()
}

func (u Users) validate() error {
	var p veto.Collector
	if u.OnDelete != "remove" && u.OnDelete != "anonymize" {
		p.Addf("on_delete", "must be remove or anonymize")
	}
	for i, prefix := range u.MachinePrefixes {
		if prefix == "" || strings.ContainsFunc(prefix, unicode.IsSpace) {
			p.Addf(at("machine_prefixes", i), "must be a prefix of IDs, without spaces")
		}
	}
	return p.Err()
}

// httpURL parses an http or https URL with a host, and returns nil for
// anything else.
func httpURL(s string) *url.URL {
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
		return nil
	}
	return u
}

// validToken reports whether s is a non-empty NATS subject token.
func validToken(s string) bool {
	return s != "" && !strings.ContainsFunc(s, func(r rune) bool {
		return r <= ' ' || r == '.' || r == '*' || r == '>' || r > 0x7e
	})
}

// validSubject reports whether s is a NATS subject of literal tokens.
func validSubject(s string) bool {
	for t := range strings.SplitSeq(s, ".") {
		if !validToken(t) {
			return false
		}
	}
	return true
}
