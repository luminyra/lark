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
	"strconv"
	"time"

	"github.com/luminyra/beam"
	"github.com/luminyra/dove"
	"github.com/luminyra/lark/internal/adapter/meter"
	"github.com/luminyra/lark/internal/adapter/ward"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/moor"
)

// PushStore reads what a notification needs, as the store does.
type PushStore interface {
	Conversation(ctx context.Context, app string, id int64) (chat.Conversation, error)
	Members(ctx context.Context, conversation int64) ([]chat.Membership, error)
	UserName(ctx context.Context, app, user string) (string, error)
	Badge(ctx context.Context, app, user string) (int64, error)
}

// Locator finds the connections of users, as moor.Locator does.
type Locator interface {
	Lookup(ctx context.Context, users ...string) ([]moor.Route, error)
}

// TargetCache holds users' push tokens, as *ward.Targets does.
type TargetCache interface {
	Get(ctx context.Context, app, user string) ([]ward.Target, error)
	Forget(ctx context.Context, app, user string)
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

// Texts are the words of notifications that cannot show a message's
// content.
type Texts struct {
	// Hidden is the title of every notification when previews are
	// hidden.
	Hidden string `yaml:"hidden" env:"HIDDEN" default:"New message"`
	Image  string `yaml:"image" env:"IMAGE" default:"[Image]"`
	File   string `yaml:"file" env:"FILE" default:"[File]"`
	Audio  string `yaml:"audio" env:"AUDIO" default:"[Voice message]"`
	Video  string `yaml:"video" env:"VIDEO" default:"[Video]"`
	Custom string `yaml:"custom" env:"CUSTOM" default:"[Message]"`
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

// Push is the publisher of the push outbox's relay: it sends push
// notifications of new messages to the members who do not have the app in
// the foreground.
//
// A recipient's session gets a notification unless it has a route that is
// not in the background: a device that is connected with the app open gets
// the frame instead, while one whose app is in the background, or that is
// not connected at all, gets the notification as well. Members who muted
// the conversation get none, and neither does the sender. PushKit tokens
// (apns_voip) are for calls and get none either.
//
// Each notification collapses with the conversation's earlier ones, and
// its badge is the recipient's unread count over the conversations they
// did not mute. A token that its service reports as Unregistered is
// dropped from the cache and reported to ward, which clears it; a
// Retryable failure is staged again, keyed by the token, and sent after a
// growing delay, up to MaxAttempts times.
type Push struct {
	Store   PushStore
	Locator Locator
	Targets TargetCache
	Ward    Unregisterer
	// Senders send each app's notifications, by app ID.
	Senders map[string]Sender
	// Stage stages a retry in the push outbox, in a transaction of its
	// own.
	Stage func(ctx context.Context, msg dove.Message) error
	// HidePreviews shows Texts.Hidden instead of names and content.
	HidePreviews bool
	Texts        Texts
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

// retry is a notification to send to one token again.
type retry struct {
	App          string            `json:"app"`
	User         string            `json:"user"`
	Target       beam.Target       `json:"target"`
	Notification beam.Notification `json:"notification"`
	Attempt      int               `json:"attempt"`
	NotBefore    time.Time         `json:"not_before"`
}

// errNotDue makes the relay try a retry again later.
var errNotDue = errors.New("delivery: push retry not due yet")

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
	e, err := decode[chats.NotifyEvent](payload)
	if err != nil {
		return err
	}
	sender := p.Senders[e.App]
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
	muted := 0
	for _, m := range members {
		switch {
		case m.UserID == e.SenderID, m.JoinSeq > e.Seq:
		case m.Muted:
			muted++
		default:
			users = append(users, m.UserID)
		}
	}
	p.Metrics.Skipped(ctx, "muted", muted)
	if len(users) == 0 {
		return nil
	}
	routes, err := p.Locator.Lookup(ctx, users...)
	if err != nil {
		return err
	}
	foreground := map[string]bool{}
	for _, r := range routes {
		if !r.Background {
			foreground[r.User+"\x00"+r.Session] = true
		}
	}
	n, err := p.notification(ctx, e, c)
	if err != nil {
		return err
	}
	for _, user := range users {
		if err := p.send(ctx, e.App, user, n, sender, foreground); err != nil {
			return err
		}
	}
	return nil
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
	if p.HidePreviews {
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

func (p *Push) send(ctx context.Context, app, user string, n beam.Notification, sender Sender, foreground map[string]bool) error {
	all, err := p.Targets.Get(ctx, app, user)
	if err != nil {
		return err
	}
	var targets []beam.Target
	online := false
	for _, t := range all {
		switch {
		case t.Provider == "apns_voip":
		case foreground[user+"\x00"+t.SessionID]:
			online = true
		default:
			targets = append(targets, beam.Target{Provider: senderName(t), Token: t.Token})
		}
	}
	if len(targets) == 0 {
		reason := "no_targets"
		if online {
			reason = "online"
		}
		p.Metrics.Skipped(ctx, reason, 1)
		return nil
	}
	badge, err := p.Store.Badge(ctx, app, user)
	if err != nil {
		return err
	}
	n.Badge = new(int(badge))
	return p.handle(ctx, app, user, n, 1, sender.Send(ctx, n, targets...))
}

// handle acts on the results of a send: it forgets refused tokens and
// stages retries.
func (p *Push) handle(ctx context.Context, app, user string, n beam.Notification, attempt int, results beam.Results) error {
	forgot := false
	for _, r := range results {
		p.Metrics.Push(ctx, r.Provider, r.Status.String(), 1)
		switch r.Status {
		case beam.Unregistered:
			if !forgot {
				p.Targets.Forget(ctx, app, user)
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
			wait := max(r.RetryAfter, time.Duration(1<<attempt)*time.Second)
			if err := p.stageRetry(ctx, retry{App: app, User: user, Target: r.Target, Notification: n, Attempt: attempt + 1, NotBefore: p.now().Add(wait)}); err != nil {
				return err
			}
		case beam.Failed:
			p.logger().WarnContext(ctx, "push notification failed", slog.String("provider", r.Provider), slog.Any("error", r.Err))
		}
	}
	return nil
}

func (p *Push) stageRetry(ctx context.Context, r retry) error {
	payload, err := json.Marshal(r)
	if err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(r.Target.Provider + "\x00" + r.Target.Token))
	return p.Stage(ctx, dove.Message{
		Topic: TopicPushRetry, Key: "t:" + hex.EncodeToString(sum[:16]), Payload: payload,
		Headers: map[string]string{dove.HeaderContentType: "application/json"}, DeliverAt: r.NotBefore,
	})
}

func (p *Push) retry(ctx context.Context, payload []byte) error {
	r, err := decode[retry](payload)
	if err != nil {
		return err
	}
	if p.now().Before(r.NotBefore) {
		// The outbox relays at once whatever DeliverAt says, so a retry
		// fails until it is due, and the relay backs off.
		return errNotDue
	}
	sender := p.Senders[r.App]
	if sender == nil {
		return nil
	}
	return p.handle(ctx, r.App, r.User, r.Notification, r.Attempt, sender.Send(ctx, r.Notification, r.Target))
}
