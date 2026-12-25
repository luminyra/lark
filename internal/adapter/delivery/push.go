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
// none.
type Senders interface {
	Sender(app string) Sender
}

// Texts are the words of notifications that cannot show a message's
// content.
type Texts struct {
	// Hidden is the title of every notification when previews are
	// hidden.
	Hidden string `toml:"hidden" env:"HIDDEN" default:"New message"`
	Image  string `toml:"image" env:"IMAGE" default:"[Image]"`
	File   string `toml:"file" env:"FILE" default:"[File]"`
	Audio  string `toml:"audio" env:"AUDIO" default:"[Voice message]"`
	Video  string `toml:"video" env:"VIDEO" default:"[Video]"`
	Custom string `toml:"custom" env:"CUSTOM" default:"[Message]"`
}

func (t Texts) of(kind chat.Kind) string {
	switch kind {
	case chat.Image:
		return t.Image
	case chat.File:
		return t.File
	case chat.Audio:
		return t.Audio
	case chat.Video:
		return t.Video
	case chat.Custom:
		return t.Custom
	}
	return ""
}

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
// (apns_voip) are for calls and get none either.
//
// Each notification collapses with the conversation's earlier ones, and
// its badge is the recipient's unread count over the conversations they
// did not mute. A token that its service reports as Unregistered is
// dropped from the cache and reported to ward, which clears it; a
// Retryable failure is staged again, keyed by the token, to be delivered
// after a growing delay, up to MaxAttempts times. Before a retry goes
// out, the recipient's membership is read again: one who left the
// conversation, or muted it, meanwhile gets nothing, and the others get
// their badge as it is then.
//
// A notification that reached some recipients is never sent again as a
// whole: a recipient whose push tokens cannot be looked up is retried
// alone, and a retry that cannot be staged is logged and given up. Only a
// notification that reached nobody fails, for the relay to retry.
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

func (p *Push) deliver(ctx context.Context, e notice, only string, attempt int) error {
	sender := p.Senders.Sender(e.App)
	if sender == nil {
		return nil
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
	var users []string
	muted, machines := 0, 0
	for _, m := range members {
		switch {
		case only != "" && m.UserID != only, m.UserID == e.SenderID, m.Floor() > e.Seq:
		case p.Machines.Is(m.UserID):
			machines++
		case m.Muted && !e.Mentioned(m.UserID):
			muted++
		default:
			users = append(users, m.UserID)
		}
	}
	p.Metrics.Skipped(ctx, "muted", muted)
	p.Metrics.Skipped(ctx, "machine", machines)
	if len(users) == 0 {
		return nil
	}
	foreground := map[Session]bool{}
	for _, s := range e.Foreground {
		foreground[s] = true
	}
	n, err := p.notification(ctx, e.NotifyEvent, c)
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
			n := n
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

// notification is what the members of c see of e: for a direct
// conversation, the sender's name over the content, and for a group, the
// group's name over the sender's name and the content.
func (p *Push) notification(ctx context.Context, e chats.NotifyEvent, c chat.Conversation) (beam.Notification, error) {
	id := strconv.FormatInt(e.ConversationID, 10)
	n := beam.Notification{
		Sound: "default", Thread: "c" + id, Collapse: "c" + id, Category: "message",
		TTL: cmp.Or(p.TTL, 24*time.Hour), MutableContent: true,
		Data: map[string]string{"conversation_id": id, "seq": strconv.FormatInt(e.Seq, 10)},
	}
	if p.HidePreviews != nil && p.HidePreviews(e.App) {
		n.Title = p.Texts.Hidden
		return n, nil
	}
	name, err := p.Store.UserName(ctx, e.App, e.SenderID)
	if err != nil {
		return n, err
	}
	name = cmp.Or(name, e.SenderID)
	body := cmp.Or(e.Preview, p.Texts.of(e.Kind))
	if c.IsGroup() {
		n.Title, n.Body = cmp.Or(c.Name, p.Texts.Hidden), name+": "+body
	} else {
		n.Title, n.Body = name, body
	}
	return n, nil
}

// senderName is the beam provider that sends to a target: the APNs
// sandbox has its own.
func senderName(t ward.Target) string {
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
			f.targets = append(f.targets, beam.Target{Provider: senderName(t), Token: t.Token})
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
	sender := p.Senders.Sender(r.App)
	if sender == nil {
		return nil
	}
	e := r.Event
	if e == nil {
		e = &chats.NotifyEvent{App: r.App}
	} else {
		if e.App != r.App {
			return dove.Permanent(errors.New("invalid token retry"))
		}
		badge, ok, err := p.recipient(ctx, *e, r.User)
		if err != nil || !ok {
			return err
		}
		r.Notification.Badge = new(int(badge))
	}
	// A retry goes to one token: if staging its next one fails, the relay
	// sends this one again, and nobody else.
	_, err = p.handle(ctx, e, r.User, r.Notification, r.Attempt, sender.Send(ctx, r.Notification, r.Target))
	return err
}

// recipient reads again whether user is to hear of e, as deliver decides,
// and their badge if so.
func (p *Push) recipient(ctx context.Context, e chats.NotifyEvent, user string) (badge int64, ok bool, err error) {
	members, err := p.Store.Members(ctx, e.ConversationID)
	if err != nil {
		return 0, false, err
	}
	i := slices.IndexFunc(members, func(m chat.Membership) bool { return m.UserID == user })
	if i < 0 || members[i].Floor() > e.Seq || members[i].Muted && !e.Mentioned(user) {
		p.Metrics.Skipped(ctx, "stale", 1)
		return 0, false, nil
	}
	badges, err := p.Store.Badges(ctx, e.App, []string{user})
	if err != nil {
		return 0, false, err
	}
	return badges[user], true, nil
}
