package delivery

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/luminyra/beam"
	"github.com/luminyra/dove"
	"github.com/luminyra/lark/internal/adapter/meter"
	"github.com/luminyra/lark/internal/adapter/ward"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
)

// PushStore reads what a notification needs, as the store does.
type PushStore interface {
	Conversation(ctx context.Context, app string, id int64) (chat.Conversation, error)
	Members(ctx context.Context, conversation int64) ([]chat.Membership, error)
	UserName(ctx context.Context, app, user string) (string, error)
	Badges(ctx context.Context, app string, users []string) (map[string]int64, error)
	// NotificationSettings has those of the users who set any.
	NotificationSettings(ctx context.Context, app string, users []string) (map[string]chat.NotificationSettings, error)
	Message(ctx context.Context, conversation, seq int64) (chat.Message, error)
	// Superseded reports whether a later message that counts, and was not
	// recalled, is in the conversation.
	Superseded(ctx context.Context, conversation, seq int64) (bool, error)
}

// TargetCache holds users' push tokens, as *ward.Targets does.
type TargetCache interface {
	Get(ctx context.Context, app, user string) ([]ward.Target, error)
	Forget(ctx context.Context, app, user string) error
}

// Unregisterer tells ward of a token that its push service refused, as
// *ward.Client does.
type Unregisterer interface {
	Unregister(ctx context.Context, app, provider, token string) error
}

// Sender sends a notification to devices, as *beam.Router does.
type Sender interface {
	Send(ctx context.Context, n beam.Notification, targets ...beam.Target) beam.Results
}

// Senders finds what sends the notifications of an app, nil for one that sends
// none. It fails while the app has push services that cannot be used, for which
// its notifications wait.
type Senders interface {
	Sender(app string) (Sender, error)
}

// ErrWaiting marks the failure of a notification that waits for the push
// settings of its app to be repaired. Trying it again at once is no use.
var ErrWaiting = errors.New("delivery: the push settings of the app cannot be used")

// DefaultMaxWait is the default of Push.MaxWait.
const DefaultMaxWait = time.Hour

// lateAfter is the age from which a notification is checked against what has
// happened since its message.
const lateAfter = time.Minute

// Session is a connection's user and session.
type Session struct {
	User    string `json:"user"`
	Session string `json:"session"`
}

// notice is a staged push notification: the message's NotifyEvent and the
// sessions that had the app in the foreground when its frame was
// delivered.
type notice struct {
	chats.NotifyEvent
	Foreground []Session `json:"foreground,omitempty"`
}

// Push is the publisher of the push outbox's relay: it sends push
// notifications of new messages to the members who do not have the app in
// the foreground.
//
// A recipient's session gets a notification unless the delivery of the
// message's frame found it connected with the app in the foreground,
// which then got the frame instead; one whose app is in the background,
// or that is not connected at all, gets the notification as well. Members who muted
// the conversation get none, unless the message mentions them, by ID or
// with everyone, and neither do the sender and Machines. PushKit tokens
// (apns_voip) are for calls and get none either. On top of that, each
// recipient's own settings say which messages they hear of, what a
// notification shows, whether it makes a sound and in which language its words
// are.
//
// Each notification collapses with the conversation's earlier ones, and
// its badge is the recipient's unread count over the conversations they
// did not mute. A token that its service reports as Unregistered is
// dropped from the cache and reported to ward, which clears it; a
// Retryable failure is staged again, keyed by the token, to be delivered
// after a growing delay, up to MaxAttempts times. Before a retry goes
// out, the recipient's membership and settings are read again: one who left
// the conversation, muted it, or wants no such notification any more gets
// nothing, and the others get it as their settings and badge are then.
//
// A notification that reached some recipients is never sent again as a
// whole: a recipient whose push tokens cannot be looked up is retried
// alone, and a retry that cannot be staged is logged and given up. Only a
// notification that reached nobody fails, for the relay to retry.
//
// While the push settings of an app cannot be used, its notifications fail with
// ErrWaiting and stay with the relay, which tries each conversation's first one
// again after a growing delay. One whose message is older than MaxWait is
// dropped: it would tell of what is no news any more, and the message itself is
// there when the app is opened. However it came to be late, a notification that
// goes out a minute or more after its message says what the message says then,
// is dropped when that was recalled, and goes to nobody who has read it. When
// there is a later message in the conversation, whose own notification follows,
// it goes to those alone whom it mentions, and to those who may not hear of the
// later one because they want nothing of machines.
type Push struct {
	Store   PushStore
	Targets TargetCache
	Ward    Unregisterer
	Senders Senders
	// HidePreviews says of an app whether its notifications show Texts.Hidden
	// instead of names and content. Nil means none do.
	HidePreviews func(app string) bool
	// Stage stages a retry in the push outbox, in a transaction of its
	// own. The outbox holds it until its DeliverAt.
	Stage func(ctx context.Context, msg dove.Message) error
	// Machines are the principals that get no notification and whose push
	// tokens are never looked up: they have no devices.
	Machines chat.Machines
	Texts    Texts
	// TTL is how long push services keep a notification for an offline
	// device. Zero means a day.
	TTL time.Duration
	// MaxAttempts bounds the sends of one notification to one token. Zero
	// means 5.
	MaxAttempts int
	// MaxWait is how long after its message a notification may wait for push
	// settings that can be used. Zero means DefaultMaxWait.
	MaxWait time.Duration
	// Now is the clock of retries. Nil means time.Now.
	Now     func() time.Time
	Metrics *meter.Metrics
	Logger  *slog.Logger
}

var _ dove.Publisher = (*Push)(nil)

// retry is a notification to send to one token again, or, with Member,
// a member whose push tokens could not be looked up.
type retry struct {
	Member *notice `json:"member,omitempty"`
	// Event is the message of a retry to a token, whose recipient is
	// checked again before it goes out. Retries staged before it was
	// added have none, and go out unchecked.
	Event        *chats.NotifyEvent `json:"event,omitempty"`
	App          string             `json:"app"`
	User         string             `json:"user"`
	Target       beam.Target        `json:"target"`
	Notification beam.Notification  `json:"notification"`
	Attempt      int                `json:"attempt"`
}

func (p *Push) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

func (p *Push) logger() *slog.Logger { return cmp.Or(p.Logger, slog.Default()) }

// Publish sends the notifications of each message.
func (p *Push) Publish(ctx context.Context, msgs ...dove.Message) error {
	for _, msg := range msgs {
		var err error
		switch msg.Topic {
		case TopicNotify:
			err = p.notify(ctx, msg.Payload)
		case TopicPushRetry:
			err = p.retry(ctx, msg.Payload)
		default:
			err = dove.Permanent(fmt.Errorf("delivery: unknown topic %q", msg.Topic))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (p *Push) notify(ctx context.Context, payload []byte) error {
	e, err := decode[notice](payload)
	if err != nil {
		return err
	}
	return p.deliver(ctx, e, "", 1)
}

// sender returns what sends the notifications of the app of e, nil when e is
// dropped, or fails with ErrWaiting.
func (p *Push) sender(ctx context.Context, e chats.NotifyEvent) (Sender, error) {
	s, err := p.Senders.Sender(e.App)
	if err == nil {
		return s, nil
	}
	if p.now().Sub(e.At) < cmp.Or(p.MaxWait, DefaultMaxWait) {
		return nil, fmt.Errorf("%w: %w", ErrWaiting, err)
	}
	p.Metrics.Skipped(ctx, "expired", 1)
	p.logger().WarnContext(ctx, "push notification dropped: the push settings of its app could not be used for too long",
		slog.String("app", e.App), slog.Int64("conversation_id", e.ConversationID), slog.Int64("seq", e.Seq))
	return nil, nil
}

// late is what has happened since the message of a notification, for one that
// goes out late.
type late struct {
	// is says that it is late, gone that there is no such message any more, and
	// superseded that there is a later one.
	is, gone, superseded bool
}

// catchUp brings e up to what its message says now, if it is late.
func (p *Push) catchUp(ctx context.Context, e *chats.NotifyEvent) (late, error) {
	if e.At.IsZero() || p.now().Sub(e.At) < lateAfter {
		return late{}, nil
	}
	m, err := p.Store.Message(ctx, e.ConversationID, e.Seq)
	if errors.Is(err, chat.ErrMessageNotFound) || err == nil && m.Recalled {
		p.Metrics.Skipped(ctx, "stale", 1)
		return late{is: true, gone: true}, nil
	}
	if err != nil {
		return late{}, err
	}
	e.Preview, e.FileName = m.Content.Preview(), m.Content.FileName()
	e.Mentions, e.MentionAll = m.Content.Mentions, m.Content.MentionAll
	superseded, err := p.Store.Superseded(ctx, e.ConversationID, e.Seq)
	return late{is: true, superseded: superseded}, err
}

// passes reports whether m, a member with the settings, is not to hear of e
// because it is late.
func (l late) passes(e chats.NotifyEvent, m chat.Membership, settings chat.NotificationSettings) bool {
	return l.is && (m.ReadSeq >= e.Seq || l.superseded && !e.Mentioned(m.UserID) && !settings.MuteMachines)
}

// wants reports whether settings let user hear of e, direct as by direct.
func (p *Push) wants(settings chat.NotificationSettings, e chats.NotifyEvent, direct bool, user string) bool {
	return settings.Wants(direct, e.Mentioned(user), p.Machines.Is(e.SenderID))
}

// direct reports whether what is said in c can only be meant for the recipient:
// in a direct conversation, and in a group whose other members are all machines.
func (p *Push) direct(c chat.Conversation, members []chat.Membership) bool {
	if !c.IsGroup() {
		return true
	}
	people := 0
	for _, m := range members {
		if p.Machines.Is(m.UserID) {
			continue
		}
		// The second person settles it, however large the group is.
		if people++; people > 1 {
			return false
		}
	}
	return true
}

func (p *Push) deliver(ctx context.Context, e notice, only string, attempt int) error {
	sender, err := p.sender(ctx, e.NotifyEvent)
	if err != nil || sender == nil {
		return err
	}
	since, err := p.catchUp(ctx, &e.NotifyEvent)
	if err != nil || since.gone {
		return err
	}
	c, err := p.Store.Conversation(ctx, e.App, e.ConversationID)
	if errors.Is(err, chat.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	members, err := p.Store.Members(ctx, e.ConversationID)
	if err != nil {
		return err
	}
	var candidates []chat.Membership
	var ids []string
	muted, machines, passed, unwanted := 0, 0, 0, 0
	for _, m := range members {
		switch {
		case only != "" && m.UserID != only, m.UserID == e.SenderID, m.Floor() > e.Seq:
		case p.Machines.Is(m.UserID):
			machines++
		case m.Muted && !e.Mentioned(m.UserID):
			muted++
		default:
			candidates, ids = append(candidates, m), append(ids, m.UserID)
		}
	}
	var settings map[string]chat.NotificationSettings
	if len(ids) > 0 {
		if settings, err = p.Store.NotificationSettings(ctx, e.App, ids); err != nil {
			return err
		}
	}
	var users []string
	direct := p.direct(c, members)
	for _, m := range candidates {
		switch own := settings[m.UserID]; {
		case since.passes(e.NotifyEvent, m, own):
			passed++
		case !p.wants(own, e.NotifyEvent, direct, m.UserID):
			unwanted++
		default:
			users = append(users, m.UserID)
		}
	}
	p.Metrics.Skipped(ctx, "muted", muted)
	p.Metrics.Skipped(ctx, "machine", machines)
	p.Metrics.Skipped(ctx, "stale", passed)
	p.Metrics.Skipped(ctx, "settings", unwanted)
	if len(users) == 0 {
		return nil
	}
	foreground := map[Session]bool{}
	for _, s := range e.Foreground {
		foreground[s] = true
	}
	name, err := p.senderName(ctx, e.NotifyEvent)
	if err != nil {
		return err
	}
	devices := make([]found, len(users))
	each(users, func(i int, user string) { devices[i] = p.find(ctx, e.App, user, foreground) })
	var reachable []string
	for i, f := range devices {
		if len(f.targets) > 0 {
			reachable = append(reachable, users[i])
		}
	}
	var badges map[string]int64
	if len(reachable) > 0 {
		if badges, err = p.Store.Badges(ctx, e.App, reachable); err != nil {
			return err
		}
	}
	// Every query is complete before the first send or staged retry, so that
	// a failed one fails the notification while it can still be retried as a
	// whole.
	var delivered atomic.Bool
	failures := make([]error, len(users))
	each(users, func(i int, user string) {
		f := devices[i]
		switch {
		case f.err != nil:
			failures[i] = p.retryMember(ctx, e, user, attempt, f.err)
		case len(f.targets) == 0:
			p.Metrics.Skipped(ctx, f.skipped, 1)
		default:
			n := p.notification(e.NotifyEvent, c, name, user, settings[user])
			n.Badge = new(int(badges[user]))
			sent, err := p.handle(ctx, &e.NotifyEvent, user, n, attempt, sender.Send(ctx, n, f.targets...))
			if sent {
				delivered.Store(true)
			}
			failures[i] = err
		}
	})
	err = errors.Join(failures...)
	if err != nil && delivered.Load() {
		// Retrying the whole notification would notify again those who
		// got it: the failed recipients are given up instead.
		p.logger().WarnContext(ctx, "push notification not delivered to every recipient",
			slog.Int64("conversation_id", e.ConversationID), slog.Int64("seq", e.Seq), slog.Any("error", err))
		return nil
	}
	return err
}

// hidden reports whether nobody in app is to see names and content.
func (p *Push) hidden(app string) bool { return p.HidePreviews != nil && p.HidePreviews(app) }

// senderName returns the name of who sent e, "" when there is none, or nobody
// is to see it.
func (p *Push) senderName(ctx context.Context, e chats.NotifyEvent) (string, error) {
	if p.hidden(e.App) {
		return "", nil
	}
	return p.Store.UserName(ctx, e.App, e.SenderID)
}

// notification is what user sees of e, sent by name, as their settings say: for
// a direct conversation, the sender's name over the content, and for a group,
// the group's name over the sender's name and the content. IDs mean nothing to
// people, so a sender without a name is left out.
func (p *Push) notification(e chats.NotifyEvent, c chat.Conversation, name, user string, settings chat.NotificationSettings) beam.Notification {
	id := strconv.FormatInt(e.ConversationID, 10)
	n := beam.Notification{
		Sound: "default", Thread: "c" + id, Collapse: "c" + id, Category: "message",
		TTL: cmp.Or(p.TTL, 24*time.Hour), MutableContent: true,
		Data: map[string]string{"conversation_id": id, "seq": strconv.FormatInt(e.Seq, 10)},
	}
	if settings.Silent {
		n.Sound = ""
	}
	texts := p.Texts.in(settings.Language)
	if settings.Preview == chat.PreviewHidden || p.hidden(e.App) {
		n.Title = texts.Hidden
		return n
	}
	n.Title, n.Body = cmp.Or(name, texts.Hidden), texts.Sent
	if settings.Preview != chat.PreviewSender {
		n.Body = cmp.Or(texts.content(e), texts.Sent)
	}
	if c.IsGroup() {
		n.Title = cmp.Or(c.Name, texts.Hidden)
		if name != "" {
			n.Body = name + ": " + n.Body
		}
	}
	if e.Mentioned(user) {
		n.Body = texts.Mention + " " + n.Body
	}
	return n
}

// providerName is the beam provider that sends to a target: the APNs
// sandbox has its own.
func providerName(t ward.Target) string {
	if t.Provider == "apns" && t.Environment == "sandbox" {
		return "apns_sandbox"
	}
	return t.Provider
}

// each runs fn for every user, eight at a time.
func each(users []string, fn func(i int, user string)) {
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for i, user := range users {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			fn(i, user)
		})
	}
	wg.Wait()
}

// found are the devices of a user to notify, or why there are none.
type found struct {
	targets []beam.Target
	skipped string
	err     error
}

// find looks up the devices of user that do not have the app in the
// foreground.
func (p *Push) find(ctx context.Context, app, user string, foreground map[Session]bool) found {
	all, err := p.Targets.Get(ctx, app, user)
	if err != nil {
		return found{err: err}
	}
	f := found{skipped: "no_targets"}
	for _, t := range all {
		switch {
		case t.Provider == "apns_voip":
		case foreground[Session{User: user, Session: t.SessionID}]:
			f.skipped = "online"
		default:
			f.targets = append(f.targets, beam.Target{Provider: providerName(t), Token: t.Token})
		}
	}
	return f
}

// retryMember stages e again for user alone, whose lookup failed with err.
func (p *Push) retryMember(ctx context.Context, e notice, user string, attempt int, err error) error {
	if attempt >= cmp.Or(p.MaxAttempts, 5) {
		p.logger().WarnContext(ctx, "push recipient lookup given up", slog.Any("error", err))
		return nil
	}
	if p.Stage == nil {
		return err
	}
	e.Foreground = slices.DeleteFunc(slices.Clone(e.Foreground), func(s Session) bool { return s.User != user })
	return p.stageRetry(ctx, retry{App: e.App, User: user, Member: &e, Attempt: attempt + 1}, p.now().Add(retryDelay(attempt)))
}

// handle acts on the results of a send of e's notification n: it forgets
// refused tokens and stages retries. It reports whether any device got n,
// and acts on every result before it returns the failures to stage
// retries.
func (p *Push) handle(ctx context.Context, e *chats.NotifyEvent, user string, n beam.Notification, attempt int, results beam.Results) (bool, error) {
	app := e.App
	forgot, delivered := false, false
	var failures []error
	for _, r := range results {
		p.Metrics.Push(ctx, r.Provider, r.Status.String(), 1)
		switch r.Status {
		case beam.Sent:
			delivered = true
		case beam.Unregistered:
			if !forgot {
				if err := p.Targets.Forget(ctx, app, user); err != nil {
					p.logger().WarnContext(ctx, "push cache invalidation failed", slog.Any("error", err))
				}
				forgot = true
			}
			provider := r.Provider
			if provider == "apns_sandbox" {
				provider = "apns"
			}
			if err := p.Ward.Unregister(ctx, app, provider, r.Token); err != nil {
				p.logger().WarnContext(ctx, "push token not unregistered at ward", slog.String("provider", provider), slog.Any("error", err))
			}
		case beam.Retryable:
			if attempt >= cmp.Or(p.MaxAttempts, 5) {
				p.logger().WarnContext(ctx, "push notification given up", slog.String("provider", r.Provider), slog.Any("error", r.Err))
				continue
			}
			wait := max(r.RetryAfter, retryDelay(attempt))
			if err := p.stageRetry(ctx, retry{App: app, User: user, Event: e, Target: r.Target, Notification: n, Attempt: attempt + 1}, p.now().Add(wait)); err != nil {
				failures = append(failures, err)
			}
		case beam.Failed:
			p.logger().WarnContext(ctx, "push notification failed", slog.String("provider", r.Provider), slog.Any("error", r.Err))
		}
	}
	return delivered, errors.Join(failures...)
}

func retryDelay(attempt int) time.Duration { return time.Second << min(max(attempt, 1), 12) }

// stageRetry stages r, for the relay to send at.
func (p *Push) stageRetry(ctx context.Context, r retry, at time.Time) error {
	payload, err := json.Marshal(r)
	if err != nil {
		return err
	}
	key, prefix := r.Target.Provider+"\x00"+r.Target.Token, "t:"
	if r.Member != nil {
		key, prefix = r.App+"\x00"+r.User, "u:"
	}
	sum := sha256.Sum256([]byte(key))
	return p.Stage(ctx, dove.Message{
		Topic: TopicPushRetry, Key: prefix + hex.EncodeToString(sum[:16]), Payload: payload,
		Headers: map[string]string{dove.HeaderContentType: "application/json"}, DeliverAt: at,
	})
}

func (p *Push) retry(ctx context.Context, payload []byte) error {
	r, err := decode[retry](payload)
	if err != nil {
		return err
	}
	if r.Member != nil {
		if r.User == "" || r.Member.App != r.App {
			return dove.Permanent(errors.New("invalid member retry"))
		}
		return p.deliver(ctx, *r.Member, r.User, r.Attempt)
	}
	e := r.Event
	if e == nil {
		e = &chats.NotifyEvent{App: r.App}
	} else if e.App != r.App {
		return dove.Permanent(errors.New("invalid token retry"))
	}
	sender, err := p.sender(ctx, *e)
	if err != nil || sender == nil {
		return err
	}
	if r.Event != nil {
		since, err := p.catchUp(ctx, e)
		if err != nil || since.gone {
			return err
		}
		c, err := p.Store.Conversation(ctx, e.App, e.ConversationID)
		if errors.Is(err, chat.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		settings, badge, ok, err := p.recipient(ctx, *e, c, r.User, since)
		if err != nil || !ok {
			return err
		}
		name, err := p.senderName(ctx, *e)
		if err != nil {
			return err
		}
		r.Notification = p.notification(*e, c, name, r.User, settings)
		r.Notification.Badge = new(int(badge))
	}
	// A retry goes to one token: if staging its next one fails, the relay
	// sends this one again, and nobody else.
	_, err = p.handle(ctx, e, r.User, r.Notification, r.Attempt, sender.Send(ctx, r.Notification, r.Target))
	return err
}

// recipient reads again whether user is to hear of e, a message of c, as
// deliver decides, and their settings and badge if so.
func (p *Push) recipient(ctx context.Context, e chats.NotifyEvent, c chat.Conversation, user string, since late) (own chat.NotificationSettings, badge int64, ok bool, err error) {
	members, err := p.Store.Members(ctx, e.ConversationID)
	if err != nil {
		return own, 0, false, err
	}
	settings, err := p.Store.NotificationSettings(ctx, e.App, []string{user})
	if err != nil {
		return own, 0, false, err
	}
	own = settings[user]
	i := slices.IndexFunc(members, func(m chat.Membership) bool { return m.UserID == user })
	if i < 0 || members[i].Floor() > e.Seq || members[i].Muted && !e.Mentioned(user) || since.passes(e, members[i], own) {
		p.Metrics.Skipped(ctx, "stale", 1)
		return own, 0, false, nil
	}
	if !p.wants(own, e, p.direct(c, members), user) {
		p.Metrics.Skipped(ctx, "settings", 1)
		return own, 0, false, nil
	}
	badges, err := p.Store.Badges(ctx, e.App, []string{user})
	if err != nil {
		return own, 0, false, err
	}
	return own, badges[user], true, nil
}
