// Package lark assembles and runs the lark process: its configuration, its
// adapters and the servers, relays and workers that srv runs.
package lark

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/luminyra/beam/platforms"
	"github.com/luminyra/cask"
	"github.com/luminyra/codec/toml"
	"github.com/luminyra/conf"
	"github.com/luminyra/conf/consul"
	discovery "github.com/luminyra/disc/consul"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/hail"
	"github.com/luminyra/lark/internal/adapter/delivery"
	"github.com/luminyra/lark/internal/adapter/filter"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/application/console"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/lark/internal/port/rpc"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/seal"
	"github.com/luminyra/seal/box"
	"github.com/luminyra/seal/pass"
	"github.com/luminyra/seal/workload"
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
	// Reports are what members report of others to the operators, in the
	// apps that have them on.
	Reports Reports `toml:"reports" env:"REPORTS" reload:"restart"`
	// Console serves the API of lark's web console to its operators.
	Console Console `toml:"console" env:"CONSOLE" reload:"restart"`
	Filter  Filter  `toml:"filter" env:"FILTER" reload:"restart"`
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

// App is a ward app that lark serves.
type App struct {
	// ID is the app's ID, the aud of its access tokens.
	ID string `toml:"id"`
	// Name is what the console calls the app. Empty is its ID.
	Name string `toml:"name"`
	// SecretKey is one of the app's ward secret keys (sk_...), with which
	// lark reads push tokens over ward's gRPC API.
	SecretKey string `toml:"secret_key" secret:"true"`
	// Push sends the app's push notifications. Each provider is optional;
	// tokens of a provider that is not set get none.
	Push platforms.Config `toml:"push"`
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
	// Reports lets the app's users report messages to the operators, who
	// read them in the console, so console.app must be set. A report keeps a
	// copy of the messages it is of.
	Reports bool `toml:"reports"`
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
	Hash string `toml:"hash" secret:"true"`
}

// Policy returns the rules of the app for the use cases.
func (a App) Policy() chats.AppPolicy {
	p := chats.AppPolicy{AdminAdditions: a.GroupAdditions == "admin", Reports: a.Reports}
	if a.DirectAccess == "restricted" {
		p.DirectAccess = chat.AccessRestricted
	}
	if a.DirectReadReceipts != nil && !*a.DirectReadReceipts {
		p.NoDirectReceipts = true
	}
	return p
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

// Reports are the rules of members' reports of messages, in the apps with
// reports on.
type Reports struct {
	// Kinds are what a member chooses from to say what is wrong.
	Kinds []string `toml:"kinds" env:"KINDS" default:"spam,harassment,hate,violence,sexual,illegal,other"`
	// CopyRetention is how long the copies of the messages, and the
	// reporter's note, are kept after an operator settled the report.
	CopyRetention time.Duration `toml:"copy_retention" env:"COPY_RETENTION" default:"2160h"`
}

// Console says who may use lark's web console, a static site of its own that
// calls lark.admin.v1.AdminService from the browser.
type Console struct {
	// App is the ward app that operators sign in to, whose access tokens
	// the service takes. Empty, lark does not serve it.
	App string `toml:"app" env:"APP"`
	// AdminRoles are the roles in that app that let someone read, make
	// changes and open the messages of reports, and ViewerRoles those that
	// only let them read.
	AdminRoles  []string `toml:"admin_roles" env:"ADMIN_ROLES" default:"lark.admin"`
	ViewerRoles []string `toml:"viewer_roles" env:"VIEWER_ROLES" default:"lark.viewer"`
	// CORSOrigins are the origins that the console is served from, such as
	// https://lark-console.example.com. Pages of others cannot call the
	// service.
	CORSOrigins []string `toml:"cors_origins" env:"CORS_ORIGINS"`
	// AuditRetention is how long the audit log is kept.
	AuditRetention time.Duration `toml:"audit_retention" env:"AUDIT_RETENTION" default:"8760h"`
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

// reports reports whether an app has reports on.
func (c *Config) reports() bool {
	return slices.ContainsFunc(c.Apps, func(a App) bool { return a.Reports })
}

// consoleApps returns the apps as the console shows them.
func (c *Config) consoleApps() []console.App {
	out := make([]console.App, len(c.Apps))
	for i, a := range c.Apps {
		out[i] = console.App{ID: a.ID, Name: cmp.Or(a.Name, a.ID), Reports: a.Reports}
	}
	return out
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
	if len(c.Apps) == 0 {
		p.Addf("apps", "must list at least one app")
	}
	for i, a := range c.Apps {
		p.Check(at("apps", i), a.validate())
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
	p.Check("events", c.Events.validate())
	if c.Groups.MaxMembers < 2 {
		p.Addf("groups.max_members", "must be at least 2")
	}
	if c.Groups.ClientIDRetention <= 0 {
		p.Addf("groups.client_id_retention", "must be positive")
	}
	p.Check("messages", c.Messages.validate())
	p.Check("attributes", c.Attributes.validate())
	p.Check("streams", c.Streams.validate())
	p.Check("search", c.Search.validate())
	if r := c.Reactions; r.Enabled && (r.MaxPerUser < 1 || r.MaxEmojis < 1) {
		p.Addf("reactions", "max_per_user and max_emojis must be positive")
	}
	if c.reports() {
		p.Check("reports", c.Reports.validate())
	}
	p.Check("console", c.Console.validate())
	p.Check("filter", c.Filter.validate())
	p.Check("limits", c.Limits.validate())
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
	c.validateApps(&p)
	c.validateRelations(&p)
	return p.Err()
}

// validateApps reports what the apps' IDs and admin keys must not share.
func (c *Config) validateApps(p *veto.Collector) {
	apps, keys := map[string]bool{}, map[string]bool{}
	for i, a := range c.Apps {
		if apps[a.ID] && validAppID(a.ID) {
			p.Addf(at("apps", i)+".id", "is listed twice")
		}
		apps[a.ID] = true
		for j, k := range a.AdminKeys {
			if k.ID == "" || keys[k.ID] {
				p.Addf(at(at("apps", i)+".admin_keys", j)+".id", "must be the ID that lark admin-key printed, once across every app")
			}
			keys[k.ID] = true
		}
	}
	if c.Console.App != "" && apps[c.Console.App] {
		// Else a role in that app would make its users operators of all.
		p.Addf("console.app", "must be an app of its own, not one of apps")
	}
	if c.Console.App == "" && c.reports() {
		p.Addf("console.app", "must name the console's ward app for an app to have reports, which nobody could read otherwise")
	}
	for app := range c.Ward.Webhook.AppSecrets {
		if !apps[app] {
			p.Addf("ward.webhook.app_secrets."+app, "names no app in apps")
		}
	}
}

// validateRelations reports the settings that need another section's.
func (c *Config) validateRelations(p *veto.Collector) {
	if len(c.SecretKeys()) > 0 {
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

func validAppID(id string) bool { return id != "" && !strings.ContainsAny(id, "/ \t") }

func (a App) validate() error {
	var p veto.Collector
	if !validAppID(a.ID) {
		p.Addf("id", "must be an app ID without slashes or spaces")
	}
	if a.SecretKey != "" && !strings.HasPrefix(a.SecretKey, "sk_") {
		p.Addf("secret_key", "must be a secret key that ward issued, starting with sk_")
	}
	p.Check("push", a.Push.Validate())
	if a.Push.Configured() && a.SecretKey == "" {
		p.Addf("secret_key", "is required to read push tokens from ward")
	}
	if a.DirectAccess != "" && a.DirectAccess != "open" && a.DirectAccess != "restricted" {
		p.Addf("direct_access", "must be open or restricted")
	}
	if a.GroupAdditions != "" && a.GroupAdditions != "open" && a.GroupAdditions != "admin" {
		p.Addf("group_additions", "must be open or admin")
	}
	for i, k := range a.AdminKeys {
		if k.Name == "" {
			p.Addf(at("admin_keys", i)+".name", "must say whose key it is")
		}
		if _, err := adminKeyHash(k.Hash); err != nil {
			p.Addf(at("admin_keys", i)+".hash", "must be the hex SHA-256 that lark admin-key printed")
		}
	}
	return p.Err()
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
	if m.RecallWindow < 0 || m.EditWindow < 0 {
		p.Addf("recall_window", "recall_window and edit_window must not be negative")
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

func (r Reports) validate() error {
	var p veto.Collector
	if len(r.Kinds) == 0 {
		p.Addf("kinds", "must name a kind for members to choose")
	}
	for i, k := range r.Kinds {
		if !chat.ValidReportKind(k) || slices.Index(r.Kinds, k) != i {
			p.Addf(at("kinds", i), "must be a name of its own, of lower case letters, digits, _ and -")
		}
	}
	if r.CopyRetention <= 0 {
		p.Addf("copy_retention", "must be positive")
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
	if !validAppID(k.App) {
		p.Addf("app", "must be an app ID without slashes or spaces")
	}
	for field, roles := range map[string][]string{"admin_roles": k.AdminRoles, "viewer_roles": k.ViewerRoles} {
		for i, r := range roles {
			if strings.TrimSpace(r) == "" {
				p.Addf(at(field, i), "must name a role")
			}
		}
	}
	if len(k.AdminRoles)+len(k.ViewerRoles) == 0 {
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

func (f Filter) validate() error {
	var p veto.Collector
	switch f.Mode {
	case filter.Mask, filter.Reject:
		if len(f.Words) == 0 {
			p.Addf("words", "must name word lists when the filter is on")
		}
	case filter.Off:
	default:
		p.Addf("mode", "must be mask, reject or off")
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
