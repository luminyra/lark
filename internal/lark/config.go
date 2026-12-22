// Package lark assembles and runs the lark process: its configuration, its
// adapters and the servers, relays and workers that srv runs.
package lark

import (
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/luminyra/beam/apns"
	"github.com/luminyra/beam/fcm"
	"github.com/luminyra/beam/wns"
	"github.com/luminyra/cask"
	"github.com/luminyra/codec/toml"
	"github.com/luminyra/conf"
	"github.com/luminyra/conf/consul"
	discovery "github.com/luminyra/disc/consul"
	"github.com/luminyra/hail"
	"github.com/luminyra/lark/internal/adapter/delivery"
	"github.com/luminyra/lark/internal/adapter/filter"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/lark/internal/port/rpc"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/seal"
	"github.com/luminyra/seal/pass"
	"github.com/luminyra/silo"
	"github.com/luminyra/sl"
	"github.com/luminyra/srv"
	"github.com/luminyra/veto"
)

// Config is the whole configuration. lark reloads it while it runs, but only
// the webhook secrets under ward.webhook take effect at once; a change to any
// other setting, tagged reload:"restart", is logged and waits for the next
// start. The word lists reload on their own, as filter.reload says.
type Config struct {
	// Apps are the ward apps lark serves. Each has its own users and
	// conversations.
	Apps     []App           `toml:"apps" reload:"restart"`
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
	// Reactions are the emoji that members put on messages.
	Reactions Reactions `toml:"reactions" env:"REACTIONS" reload:"restart"`
	Filter    Filter    `toml:"filter" env:"FILTER" reload:"restart"`
	Limits    Limits    `toml:"limits" env:"LIMITS" reload:"restart"`
	Uploads   Uploads   `toml:"uploads" env:"UPLOADS" reload:"restart"`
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
}

// App is a ward app that lark serves.
type App struct {
	// ID is the app's ID, the aud of its access tokens.
	ID string `toml:"id"`
	// SecretKey is one of the app's ward secret keys (sk_...), with which
	// lark reads push tokens over ward's gRPC API.
	SecretKey string `toml:"secret_key" secret:"true"`
	// Push sends the app's push notifications. Each provider is optional;
	// tokens of a provider that is not set get none.
	Push AppPush `toml:"push"`
	// DirectAccess is open, where pairs of users talk directly unless the
	// app's backend denies them, or restricted, where they talk only once
	// it allows them, with AdminService.SetDirectAccess. Empty is open.
	DirectAccess string `toml:"direct_access"`
	// DirectReadReceipts tells the other user of a direct conversation how
	// far one read. Unset is on.
	DirectReadReceipts *bool `toml:"direct_read_receipts"`
	// GroupAdditions is open, where owners, admins and, with
	// groups.members_can_add, members add members, or admin, where only
	// the app's backend adds them, with AdminService.AddMembers, and users
	// create groups without members. Empty is open.
	GroupAdditions string `toml:"group_additions"`
	// AdminKeys are the keys of the app's trusted backends, which call
	// AdminService. lark admin-key makes one. None leaves the app without
	// an admin.
	AdminKeys []AdminKey `toml:"admin_keys"`
}

// AdminKey is the record of an admin key: its ID and the SHA-256 hash of
// the whole key, as lark admin-key prints them. The key itself is not
// kept.
type AdminKey struct {
	// Name says whose key it is, for logs.
	Name string `toml:"name"`
	ID   string `toml:"id"`
	// Hash is the hex SHA-256 of the key.
	Hash string `toml:"hash"`
}

// Policy returns the rules of the app for the use cases.
func (a App) Policy() chats.AppPolicy {
	p := chats.AppPolicy{AdminAdditions: a.GroupAdditions == "admin"}
	if a.DirectAccess == "restricted" {
		p.DirectAccess = chat.AccessRestricted
	}
	if a.DirectReadReceipts != nil && !*a.DirectReadReceipts {
		p.NoDirectReceipts = true
	}
	return p
}

// AppPush configures the push services of an app.
type AppPush struct {
	// APNs sends to tokens of the production environment.
	APNs *apns.Config `toml:"apns"`
	// APNsSandbox sends to tokens of the sandbox environment, from builds
	// with a development profile. Its development setting is forced on.
	APNsSandbox *apns.Config `toml:"apns_sandbox"`
	FCM         *fcm.Config  `toml:"fcm"`
	WNS         *wns.Config  `toml:"wns"`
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
	// Address is ward's gRPC address, host:port, or disc:///ward with
	// discovery.enabled. Required when an app has a secret key.
	Address string `toml:"address" env:"ADDRESS" reload:"restart"`
	// Insecure calls ward without TLS, inside a private network only.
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
	// adds the suffix -sessions-v2.
	Group string `toml:"group" env:"GROUP" default:"lark"`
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
	URL       string `toml:"url" env:"URL" default:"nats://127.0.0.1:4222"`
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
	// HidePreviews keeps names and message content out of notifications,
	// which then say texts.hidden.
	HidePreviews bool `toml:"hide_previews" env:"HIDE_PREVIEWS"`
	// TTL is how long push services keep a notification for an offline
	// device.
	TTL time.Duration `toml:"ttl" env:"TTL" default:"24h"`
	// MaxAttempts bounds the sends of one notification to one token.
	MaxAttempts int            `toml:"max_attempts" env:"MAX_ATTEMPTS" default:"5"`
	Texts       delivery.Texts `toml:"texts" env:"TEXTS"`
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

// Groups limits groups.
type Groups struct {
	MaxMembers int `toml:"max_members" env:"MAX_MEMBERS" default:"1000"`
	// MembersCanAdd lets members who are not admins add members.
	MembersCanAdd bool `toml:"members_can_add" env:"MEMBERS_CAN_ADD" default:"true"`
	// MembersCanMentionAll lets members who are not admins mention
	// everyone in a group.
	MembersCanMentionAll bool `toml:"members_can_mention_all" env:"MEMBERS_CAN_MENTION_ALL"`
	// ReadReceipts sends read receipts in groups up to
	// delivery.full_push_limit members, as in direct conversations.
	ReadReceipts bool `toml:"read_receipts" env:"READ_RECEIPTS"`
}

// Messages limits messages.
type Messages struct {
	MaxTextBytes   int `toml:"max_text_bytes" env:"MAX_TEXT_BYTES" default:"16384"`
	MaxCustomBytes int `toml:"max_custom_bytes" env:"MAX_CUSTOM_BYTES" default:"32768"`
	// MaxMentions bounds the users one message mentions.
	MaxMentions int `toml:"max_mentions" env:"MAX_MENTIONS" default:"50"`
	// RecallWindow is how long a sender may recall; zero is always.
	RecallWindow time.Duration `toml:"recall_window" env:"RECALL_WINDOW" default:"2m"`
	// EditWindow is how long a sender may edit a text; zero is always.
	EditWindow time.Duration `toml:"edit_window" env:"EDIT_WINDOW" default:"24h"`
	// ModeratorsRecall lets group owners and admins recall any message.
	ModeratorsRecall bool `toml:"moderators_recall" env:"MODERATORS_RECALL" default:"true"`
	// TypingTTL is how long a typing notice lasts.
	TypingTTL time.Duration `toml:"typing_ttl" env:"TYPING_TTL" default:"6s"`
	// StrictMentions refuses messages and edits that mention anyone who is
	// not a member of the conversation, agents included.
	StrictMentions bool `toml:"strict_mentions" env:"STRICT_MENTIONS"`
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

// Reactions let members react to messages with emoji.
type Reactions struct {
	// Enabled turns them on. Each posts an event of kind REACTION, which
	// client versions that do not know the kind may show as an entry.
	Enabled bool `toml:"enabled" env:"ENABLED"`
	// MaxPerUser bounds the emoji of one member on one message.
	MaxPerUser int `toml:"max_per_user" env:"MAX_PER_USER" default:"10"`
	// MaxEmojis bounds the different emoji on one message.
	MaxEmojis int `toml:"max_emojis" env:"MAX_EMOJIS" default:"50"`
}

// Filter checks texts against word lists.
type Filter struct {
	// Mode is mask, reject or off.
	Mode filter.Mode `toml:"mode" env:"MODE" default:"off"`
	// Words are glob patterns of comb word list files.
	Words []string `toml:"words" env:"WORDS"`
	// Reload is how often the files are checked for changes; zero never.
	Reload time.Duration `toml:"reload" env:"RELOAD" default:"1m"`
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
	// Stream is the JetStream stream that counts sends.
	Stream string `toml:"stream" env:"STREAM" default:"lark_limits"`
}

// Uploads limits attachments by kind.
type Uploads struct {
	Image Upload `toml:"image" env:"IMAGE"`
	File  Upload `toml:"file" env:"FILE"`
	Audio Upload `toml:"audio" env:"AUDIO"`
	Video Upload `toml:"video" env:"VIDEO"`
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
	// Housekeeping is how often old change log entries are deleted.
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
	if lookup == nil {
		lookup = os.LookupEnv
	}
	program := conf.Program{Name: "lark", Decode: Decode, Keys: "toml", Env: true, Lookup: lookup}
	key, ok := lookup("LARK_CONSUL_KEY")
	if !ok || key == "" {
		return program, nil
	}
	kv := consul.KVConfig{Key: key}
	kv.Addr, _ = lookup("LARK_CONSUL_ADDR")
	kv.Token, _ = lookup("LARK_CONSUL_TOKEN")
	program.Sources = []conf.Source{consul.KV(kv, Decode)}
	return program, []conf.Trigger{consul.Changes(kv)}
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

// AppIDs returns the IDs of the apps.
func (c *Config) AppIDs() []string {
	ids := make([]string, len(c.Apps))
	for i, a := range c.Apps {
		ids[i] = a.ID
	}
	return ids
}

// AdminKeys returns the records of every app's admin keys, each with the
// app as its tenant and the admin scope.
func (c *Config) AdminKeys() []seal.APIKey {
	var keys []seal.APIKey
	for _, a := range c.Apps {
		for _, k := range a.AdminKeys {
			hash, _ := adminKeyHash(k.Hash)
			keys = append(keys, seal.APIKey{ID: k.ID, Hash: hash, Subject: k.Name, Tenant: a.ID, Scopes: []string{rpc.AdminScope}})
		}
	}
	return keys
}

// adminKeyHash decodes the hex SHA-256 of an admin key.
func adminKeyHash(s string) ([sha256.Size]byte, error) {
	var hash [sha256.Size]byte
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != sha256.Size {
		return hash, errors.New("not a hex SHA-256")
	}
	copy(hash[:], b)
	return hash, nil
}

// Policies returns the rules of every app.
func (c *Config) Policies() map[string]chats.AppPolicy {
	out := make(map[string]chats.AppPolicy, len(c.Apps))
	for _, a := range c.Apps {
		out[a.ID] = a.Policy()
	}
	return out
}

// SecretKeys returns the ward secret key of each app that has one.
func (c *Config) SecretKeys() map[string]string {
	out := map[string]string{}
	for _, a := range c.Apps {
		if a.SecretKey != "" {
			out[a.ID] = a.SecretKey
		}
	}
	return out
}

type problems struct{ list []veto.Violation }

func (p *problems) add(field, format string, args ...any) {
	p.list = append(p.list, veto.Violation{Field: field, Reason: "INVALID", Message: fmt.Sprintf(format, args...)})
}

func (p *problems) check(field string, err error) {
	if err != nil {
		p.add(field, "%s", err)
	}
}

// target checks the address of a service that lark calls: host:port, or a
// disc:/// name when discovery resolves it.
func (p *problems) target(field, addr string, discovered bool) {
	name, ok := strings.CutPrefix(addr, "disc:///")
	switch {
	case !ok:
		p.address(field, addr)
	case !discovered:
		p.add(field, "disc:/// needs discovery.enabled")
	case name == "" || strings.ContainsAny(name, "/?#"):
		p.add(field, "must be disc:/// and a service name")
	}
}

func (p *problems) address(field, addr string) {
	if _, _, err := net.SplitHostPort(addr); err != nil {
		p.add(field, "must be host:port")
	}
}

func at(list string, i int) string { return list + "[" + strconv.Itoa(i) + "]" }

// Validate reports every invalid setting at once, as a *veto.Error.
func (c *Config) Validate() error {
	var p problems
	if len(c.Apps) == 0 {
		p.add("apps", "must list at least one app")
	}
	seen, keyIDs := map[string]bool{}, map[string]bool{}
	for i, a := range c.Apps {
		field := at("apps", i)
		switch {
		case a.ID == "" || strings.ContainsAny(a.ID, "/ \t"):
			p.add(field+".id", "must be an app ID without slashes or spaces")
		case seen[a.ID]:
			p.add(field+".id", "is listed twice")
		}
		seen[a.ID] = true
		if a.SecretKey != "" && !strings.HasPrefix(a.SecretKey, "sk_") {
			p.add(field+".secret_key", "must be a secret key that ward issued, starting with sk_")
		}
		push := a.Push
		if push.APNs != nil {
			p.check(field+".push.apns", push.APNs.Validate())
		}
		if push.APNsSandbox != nil {
			p.check(field+".push.apns_sandbox", push.APNsSandbox.Validate())
		}
		if push.FCM != nil {
			p.check(field+".push.fcm", push.FCM.Validate())
		}
		if push.WNS != nil {
			p.check(field+".push.wns", push.WNS.Validate())
		}
		if (push.APNs != nil || push.APNsSandbox != nil || push.FCM != nil || push.WNS != nil) && a.SecretKey == "" {
			p.add(field+".secret_key", "is required to read push tokens from ward")
		}
		if a.DirectAccess != "" && a.DirectAccess != "open" && a.DirectAccess != "restricted" {
			p.add(field+".direct_access", "must be open or restricted")
		}
		if a.GroupAdditions != "" && a.GroupAdditions != "open" && a.GroupAdditions != "admin" {
			p.add(field+".group_additions", "must be open or admin")
		}
		for j, k := range a.AdminKeys {
			key := at(field+".admin_keys", j)
			if k.Name == "" {
				p.add(key+".name", "must say whose key it is")
			}
			if !keyIDs[k.ID] && k.ID != "" {
				keyIDs[k.ID] = true
			} else {
				p.add(key+".id", "must be the ID that lark admin-key printed, once across every app")
			}
			if _, err := adminKeyHash(k.Hash); err != nil {
				p.add(key+".hash", "must be the hex SHA-256 that lark admin-key printed")
			}
		}
	}
	p.check("database", c.Database.Validate())
	p.address("http.addr", c.HTTP.Addr)
	p.address("grpc.addr", c.GRPC.Addr)
	if !c.Internal.Disabled {
		p.address("internal.addr", c.Internal.Addr)
	}
	c.validateAuth(&p)
	c.validateWard(&p, seen)
	if c.Delivery.FullPushLimit < 1 {
		p.add("delivery.full_push_limit", "must be positive")
	}
	if c.Delivery.Interval <= 0 || c.Push.Interval <= 0 {
		p.add("delivery.interval", "delivery.interval and push.interval must be positive")
	}
	c.validateEvents(&p)
	if c.Delivery.Concurrency < 1 || c.Push.Concurrency < 1 {
		p.add("delivery.concurrency", "delivery.concurrency and push.concurrency must be positive")
	} else if open := cmp.Or(c.Database.MaxOpenConns, 20); open > 0 && open <= c.relays() {
		p.add("database.max_open_conns", "must be above delivery.concurrency, push.concurrency and, with events, events.concurrency together, which the relays may hold at once")
	}
	if c.Groups.MaxMembers < 2 {
		p.add("groups.max_members", "must be at least 2")
	}
	if c.Messages.MaxTextBytes < 1 || c.Messages.MaxCustomBytes < 1 {
		p.add("messages.max_text_bytes", "max_text_bytes and max_custom_bytes must be positive")
	}
	if c.Messages.MaxMentions < 1 {
		p.add("messages.max_mentions", "must be positive")
	}
	if c.Messages.RecallWindow < 0 || c.Messages.EditWindow < 0 {
		p.add("messages.recall_window", "recall_window and edit_window must not be negative")
	}
	switch c.Filter.Mode {
	case filter.Mask, filter.Reject:
		if len(c.Filter.Words) == 0 {
			p.add("filter.words", "must name word lists when the filter is on")
		}
	case filter.Off:
	default:
		p.add("filter.mode", "must be mask, reject or off")
	}
	if c.Limits.SendRate < 0 || c.Limits.SendRate > 0 && c.Limits.SendWindow <= 0 {
		p.add("limits.send_rate", "must not be negative, with a positive send_window")
	}
	if c.Limits.TypingRate < 0 || c.Limits.TypingRate > 0 && c.Limits.TypingWindow <= 0 {
		p.add("limits.typing_rate", "must not be negative, with a positive typing_window")
	}
	if c.Limits.SearchRate < 0 || c.Limits.SearchRate > 0 && c.Limits.SearchWindow <= 0 {
		p.add("limits.search_rate", "must not be negative, with a positive search_window")
	}
	if s := c.Search; s.Enabled {
		if s.Timeout <= 0 || s.Interval <= 0 {
			p.add("search.timeout", "timeout and interval must be positive")
		}
		if s.BatchSize < 1 || s.BatchSize > 1000 {
			p.add("search.batch_size", "must be 1 to 1000")
		}
	}
	if r := c.Reactions; r.Enabled && (r.MaxPerUser < 1 || r.MaxEmojis < 1) {
		p.add("reactions", "max_per_user and max_emojis must be positive")
	}
	if a := c.Attributes; a.MaxCount < 1 || a.MaxKeyBytes < 1 || a.MaxValueBytes < 1 {
		p.add("attributes", "max_count, max_key_bytes and max_value_bytes must be positive")
	}
	if st := c.Streams; st.IdleTimeout <= 0 || st.Sweep <= 0 || st.Retention <= 0 || st.MaxActive < 1 {
		p.add("streams", "idle_timeout, sweep, retention and max_active must be positive")
	}
	if c.Streams.AppendRate < 0 || c.Streams.AppendRate > 0 && c.Streams.AppendWindow <= 0 {
		p.add("streams.append_rate", "must not be negative, with a positive append_window")
	}
	for i, prefix := range c.Users.MachinePrefixes {
		if prefix == "" || strings.ContainsFunc(prefix, unicode.IsSpace) {
			p.add(at("users.machine_prefixes", i), "must be a prefix of IDs, without spaces")
		}
	}
	if c.Storage != nil {
		p.check("storage", c.Storage.Validate())
	}
	if c.Sync.Margin <= 0 || c.Sync.Retention <= c.Sync.Margin || c.Sync.Housekeeping <= 0 {
		p.add("sync", "margin, retention and housekeeping must be positive, with retention above margin")
	}
	if c.Users.OnDelete != "remove" && c.Users.OnDelete != "anonymize" {
		p.add("users.on_delete", "must be remove or anonymize")
	}
	if c.IDs.Node < -1 || c.IDs.Node > 1023 {
		p.add("ids.node", "must be -1 or 0 to 1023")
	}
	if len(p.list) == 0 {
		return nil
	}
	return &veto.Error{Violations: p.list}
}

func (c *Config) validateAuth(p *problems) {
	if u, err := url.Parse(c.Auth.Issuer); err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
		p.add("auth.issuer", "must be ward's public URL, such as https://auth.example.com")
	}
	if c.Auth.JWKSURL != "" {
		switch u, err := url.Parse(c.Auth.JWKSURL); {
		case err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "":
			p.add("auth.jwks_url", "must be an http or https URL")
		case u.Scheme == "http" && !c.Auth.JWKS.AllowHTTP && !loopback(u.Hostname()):
			p.add("auth.jwks_url", "must be https, or set auth.jwks.allow_http")
		}
	}
	p.check("auth.jwks", c.Auth.JWKS.Validate())
	if c.Auth.Leeway < 0 {
		p.add("auth.leeway", "must not be negative")
	}
	for i, s := range c.Auth.GatewaySecrets {
		if b, err := decodeSecret(s); err != nil || len(b) < pass.MinSecretSize {
			p.add(at("auth.gateway_secrets", i), "must be base64 of at least %d bytes", pass.MinSecretSize)
		}
	}
}

func (c *Config) validateWard(p *problems, apps map[string]bool) {
	w := c.Ward
	if len(c.SecretKeys()) > 0 {
		p.target("ward.address", w.Address, c.Discovery.Enabled)
	}
	if w.Timeout <= 0 {
		p.add("ward.timeout", "must be positive")
	}
	if w.TargetsTTL <= 0 || w.TargetsCapacity < 1 {
		p.add("ward.targets_ttl", "targets_ttl and targets_capacity must be positive")
	}
	if e := w.Events; !e.Disabled {
		if !validToken(e.Stream) {
			p.add("ward.events.stream", "must be a stream name without '.', '*', '>' or spaces")
		}
		if !validSubject(e.SubjectPrefix) {
			p.add("ward.events.subject_prefix", "must be a NATS subject without wildcards")
		}
		if !validToken(e.Group) {
			p.add("ward.events.group", "must be a name without '.', '*', '>' or spaces")
		}
	}
	h := w.Webhook
	if !strings.HasPrefix(h.Path, "/") {
		p.add("ward.webhook.path", "must start with /")
	}
	for i, s := range h.Secrets {
		if _, err := hail.ParseSecret(s); err != nil {
			p.add(at("ward.webhook.secrets", i), "must be a webhook secret (whsec_...)")
		}
	}
	for app, secrets := range h.AppSecrets {
		field := "ward.webhook.app_secrets." + app
		if !apps[app] {
			p.add(field, "names no app in apps")
		}
		for i, s := range secrets {
			if _, err := hail.ParseSecret(s); err != nil {
				p.add(at(field, i), "must be a webhook secret (whsec_...)")
			}
		}
	}
	if h.Configured() && c.Internal.Disabled {
		p.add("ward.webhook", "is served on the internal listener, which is disabled")
	}
}

func (c *Config) validateEvents(p *problems) {
	e := c.Events
	if !e.Enabled {
		return
	}
	if !validSubject(e.SubjectPrefix) {
		p.add("events.subject_prefix", "must be a NATS subject without wildcards")
	}
	if !validToken(e.Stream) {
		p.add("events.stream", "must be a stream name without '.', '*', '>' or spaces")
	}
	if e.MaxAge < 0 {
		p.add("events.max_age", "must not be negative")
	}
	if e.Interval <= 0 || e.Concurrency < 1 {
		p.add("events.interval", "interval and concurrency must be positive")
	}
	for i, a := range c.Apps {
		if a.ID != "" && !validToken(a.ID) {
			p.add(at("apps", i)+".id", "must be a NATS subject token, without '.', '*' or '>', with events on")
		}
	}
}

// decodeSecret decodes base64, standard or URL-safe, padded or not, as
// ward's SDK reads gateway secrets.
func decodeSecret(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			return b, nil
		}
	}
	return nil, errors.New("not base64")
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

// loopback reports whether host is localhost or a loopback address, where
// seal fetches keys over plain http without allow_http.
func loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.IsLoopback()
}
