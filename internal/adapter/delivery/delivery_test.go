package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/luminyra/beam"
	"github.com/luminyra/dove"
	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/lark/internal/adapter/meter"
	"github.com/luminyra/lark/internal/adapter/ward"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/moor"
	"google.golang.org/protobuf/proto"
)

var errDown = errors.New("down")

type delivered struct {
	frame   moor.Frame
	targets []moor.Target
}

type router struct {
	got []delivered
	err error
}

func (r *router) Deliver(_ context.Context, f moor.Frame, targets ...moor.Target) error {
	r.got = append(r.got, delivered{f, targets})
	return r.err
}

type store struct {
	members []chat.Membership
	conv    chat.Conversation
	err     error
	convErr error
	names   map[string]string
	nameErr error
	badge   int64
	badgeEr error
}

func (s *store) Members(context.Context, int64) ([]chat.Membership, error) { return s.members, s.err }
func (s *store) Conversation(context.Context, string, int64) (chat.Conversation, error) {
	return s.conv, s.convErr
}
func (s *store) UserName(_ context.Context, _, user string) (string, error) {
	return s.names[user], s.nameErr
}
func (s *store) Badge(context.Context, string, string) (int64, error) { return s.badge, s.badgeEr }

func msg(t *testing.T, topic string, v any) dove.Message {
	t.Helper()
	payload, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return dove.Message{Topic: topic, Payload: payload}
}

func members(users ...string) []chat.Membership {
	out := make([]chat.Membership, len(users))
	for i, u := range users {
		out[i] = chat.Membership{UserID: u, JoinSeq: 1}
	}
	return out
}

func TestEventsStageByConversation(t *testing.T) {
	var staged []dove.Message
	pub := publisherFunc(func(_ context.Context, msgs ...dove.Message) error {
		staged = append(staged, msgs...)
		return nil
	})
	e := Events{Frames: pub, Pushes: pub}
	ctx := t.Context()
	_ = e.Message(ctx, chats.MessageEvent{Message: chat.Message{ConversationID: 7}})
	_ = e.Receipt(ctx, chats.ReceiptEvent{ConversationID: 7})
	_ = e.Changes(ctx, chats.ChangeEvent{ConversationID: 7})
	_ = e.Notify(ctx, chats.NotifyEvent{ConversationID: 7})
	var topics []string
	for _, m := range staged {
		if m.Key != "c:7" {
			t.Errorf("key %q", m.Key)
		}
		topics = append(topics, m.Topic)
	}
	if !slices.Equal(topics, []string{TopicMessage, TopicReceipt, TopicChange, TopicNotify}) {
		t.Errorf("topics %v", topics)
	}
}

type publisherFunc func(ctx context.Context, msgs ...dove.Message) error

func (f publisherFunc) Publish(ctx context.Context, msgs ...dove.Message) error {
	return f(ctx, msgs...)
}

func TestFrames(t *testing.T) {
	r := &router{}
	s := &store{members: members("a", "b", "c")}
	f := &Frames{Router: r, Members: s, FullPushLimit: 2, Metrics: meter.New(nil)}
	ctx := t.Context()

	m := chats.MessageEvent{App: "app", Type: chat.Group, Message: chat.Message{ConversationID: 1, Seq: 5, SenderID: "a"}, Session: "sa", Also: []string{"d"}}
	if err := f.Publish(ctx, msg(t, TopicMessage, m)); err != nil {
		t.Fatal(err)
	}
	got := r.got[0]
	if got.frame.Command != uint32(chatv1.Command_COMMAND_CONVERSATION_NOTICE) || len(got.targets) != 4 || got.targets[0].Except != "sa" {
		t.Fatalf("large group delivery %+v", got)
	}
	f.FullPushLimit = 0
	s.members = append(members("a", "b"), chat.Membership{UserID: "late", JoinSeq: 9})
	if err := f.Publish(ctx, msg(t, TopicMessage, m)); err != nil {
		t.Fatal(err)
	}
	got = r.got[1]
	var push chatv1.MessagePush
	if err := proto.Unmarshal(got.frame.Payload, &push); err != nil || push.GetConversationType() != chatv1.ConversationType_CONVERSATION_TYPE_GROUP {
		t.Fatalf("push %v, %v", &push, err)
	}
	if len(got.targets) != 3 {
		t.Fatalf("targets %+v: one who joined later must not get it", got.targets)
	}

	s.members = members("a", "b")
	if err := f.Publish(ctx, msg(t, TopicReceipt, chats.ReceiptEvent{ConversationID: 1, UserID: "a", ReadSeq: 3, At: time.Now()})); err != nil {
		t.Fatal(err)
	}
	if got := r.got[2]; got.frame.Command != uint32(chatv1.Command_COMMAND_READ_RECEIPT) || len(got.targets) != 1 || got.targets[0].User != "b" {
		t.Fatalf("receipt %+v", got)
	}
	if err := f.Publish(ctx, msg(t, TopicChange, chats.ChangeEvent{Users: []string{"a"}, ConversationID: 1, Type: chat.ChangeRead, Actor: "a", Session: "sa"})); err != nil {
		t.Fatal(err)
	}
	if got := r.got[3]; got.frame.Command != uint32(chatv1.Command_COMMAND_CHANGE_NOTICE) || got.targets[0].Except != "sa" {
		t.Fatalf("change %+v", got)
	}

	// Nothing to deliver.
	n := len(r.got)
	s.members = members("a")
	_ = f.Publish(ctx, msg(t, TopicReceipt, chats.ReceiptEvent{ConversationID: 1, UserID: "a"}))
	_ = f.Publish(ctx, msg(t, TopicChange, chats.ChangeEvent{}))
	s.members = nil
	_ = f.Publish(ctx, msg(t, TopicMessage, chats.MessageEvent{}))
	if len(r.got) != n {
		t.Fatalf("delivered %+v", r.got[n:])
	}

	// Failures.
	if err := f.Publish(ctx, dove.Message{Topic: "x"}); err == nil {
		t.Error("unknown topic")
	}
	for _, topic := range []string{TopicMessage, TopicReceipt, TopicChange} {
		if err := f.Publish(ctx, dove.Message{Topic: topic, Payload: []byte("{")}); err == nil {
			t.Errorf("%s: bad payload", topic)
		}
	}
	s.err = errDown
	for _, topic := range []string{TopicMessage, TopicReceipt} {
		if err := f.Publish(ctx, msg(t, topic, map[string]any{})); !errors.Is(err, errDown) {
			t.Errorf("%s: store failure: %v", topic, err)
		}
	}
	s.err, s.members, r.err = nil, members("a", "b"), errDown
	if err := f.Publish(ctx, msg(t, TopicMessage, m)); !errors.Is(err, errDown) {
		t.Errorf("router failure: %v", err)
	}
}

func TestTyping(t *testing.T) {
	r := &router{}
	typing := Typing{Router: r}
	if err := typing.Typing(t.Context(), chats.TypingEvent{ConversationID: 1, UserID: "a", Session: "sa", Typing: true, Expires: time.Now(), Users: []string{"a", "b"}}); err != nil {
		t.Fatal(err)
	}
	if err := typing.Typing(t.Context(), chats.TypingEvent{ConversationID: 1, UserID: "a", Users: []string{"b"}}); err != nil {
		t.Fatal(err)
	}
	if len(r.got) != 2 || r.got[0].targets[0].Except != "sa" {
		t.Fatalf("typing %+v", r.got)
	}
}

type locator struct {
	routes []moor.Route
	err    error
}

func (l *locator) Lookup(context.Context, ...string) ([]moor.Route, error) { return l.routes, l.err }

type cache struct {
	targets map[string][]ward.Target
	err     error
	forgot  []string
}

func (c *cache) Get(_ context.Context, _, user string) ([]ward.Target, error) {
	return c.targets[user], c.err
}

func (c *cache) Forget(_ context.Context, _, user string) { c.forgot = append(c.forgot, user) }

type unregisterer struct {
	got []string
	err error
}

func (u *unregisterer) Unregister(_ context.Context, _, provider, token string) error {
	u.got = append(u.got, provider+":"+token)
	return u.err
}

type sender struct {
	sent     []beam.Notification
	targets  []beam.Target
	statuses map[string]beam.Status
}

func (s *sender) Send(_ context.Context, n beam.Notification, targets ...beam.Target) beam.Results {
	out := make(beam.Results, len(targets))
	for i, t := range targets {
		s.sent = append(s.sent, n)
		s.targets = append(s.targets, t)
		status, ok := s.statuses[t.Token]
		if !ok {
			status = beam.Sent
		}
		out[i] = beam.Result{Target: t, Status: status}
		if status != beam.Sent {
			out[i].Err = errDown
		}
	}
	return out
}

func newPush(s *store, c *cache, l *locator, b *sender, u *unregisterer, staged *[]dove.Message) *Push {
	now := time.Unix(1000, 0)
	return &Push{
		Store: s, Locator: l, Targets: c, Ward: u, Senders: map[string]Sender{"app": b},
		Stage: func(_ context.Context, m dove.Message) error {
			*staged = append(*staged, m)
			return nil
		},
		Texts: Texts{Hidden: "New", Image: "[I]", File: "[F]", Audio: "[A]", Video: "[V]", Custom: "[C]"},
		Now:   func() time.Time { return now },
	}
}

func TestPush(t *testing.T) {
	s := &store{conv: chat.Conversation{ID: 1, Type: chat.Direct}, members: members("a", "b"), names: map[string]string{"a": "Alice"}, badge: 4}
	c := &cache{targets: map[string][]ward.Target{"b": {
		{SessionID: "s1", Provider: "apns", Token: "t1", Environment: "sandbox"},
		{SessionID: "s2", Provider: "fcm", Token: "t2"},
		{SessionID: "s2", Provider: "wns", Token: "dead"},
		{SessionID: "s2", Provider: "fcm", Token: "flaky"},
		{SessionID: "s2", Provider: "fcm", Token: "broken"},
		{SessionID: "s3", Provider: "apns_voip", Token: "voip"},
	}}}
	l := &locator{routes: []moor.Route{{User: "b", Session: "s1"}}}
	b := &sender{statuses: map[string]beam.Status{"dead": beam.Unregistered, "flaky": beam.Retryable, "broken": beam.Failed}}
	u := &unregisterer{err: errDown}
	var staged []dove.Message
	p := newPush(s, c, l, b, u, &staged)
	ctx := t.Context()

	event := chats.NotifyEvent{App: "app", ConversationID: 1, Seq: 2, SenderID: "a", Kind: chat.Image}
	if err := p.Publish(ctx, msg(t, TopicNotify, event)); err != nil {
		t.Fatal(err)
	}
	// s1 is in the foreground; the VoIP token gets nothing.
	var tokens []string
	for _, tg := range b.targets {
		tokens = append(tokens, tg.Provider+":"+tg.Token)
	}
	if !slices.Equal(tokens, []string{"fcm:t2", "wns:dead", "fcm:flaky", "fcm:broken"}) {
		t.Fatalf("sent to %v", tokens)
	}
	if n := b.sent[0]; n.Title != "Alice" || n.Body != "[I]" || *n.Badge != 4 {
		t.Fatalf("notification %+v", n)
	}
	if !slices.Equal(u.got, []string{"wns:dead"}) || !slices.Equal(c.forgot, []string{"b"}) {
		t.Fatalf("unregistered %v, forgot %v", u.got, c.forgot)
	}
	if len(staged) != 1 || staged[0].Topic != TopicPushRetry {
		t.Fatalf("staged %+v", staged)
	}

	// The retry waits until it is due, then goes to that token alone.
	if err := p.Publish(ctx, staged[0]); !errors.Is(err, errNotDue) {
		t.Fatalf("early retry: %v", err)
	}
	p.Now = func() time.Time { return time.Unix(2000, 0) }
	b.targets, b.statuses["flaky"] = nil, beam.Retryable
	p.MaxAttempts = 2
	if err := p.Publish(ctx, staged[0]); err != nil {
		t.Fatal(err)
	}
	if len(b.targets) != 1 || b.targets[0].Token != "flaky" || len(staged) != 1 {
		t.Fatalf("retried to %v, staged %d: the second attempt is the last", b.targets, len(staged))
	}

	// A group shows its name, and hidden previews hide everything.
	s.conv = chat.Conversation{ID: 1, Type: chat.Group, Name: "Team"}
	n, err := p.notification(ctx, chats.NotifyEvent{SenderID: "zed", Kind: chat.Text, Preview: "hi"}, s.conv)
	if err != nil || n.Title != "Team" || n.Body != "zed: hi" {
		t.Fatalf("group notification %+v, %v", n, err)
	}
	p.HidePreviews = true
	if n, _ := p.notification(ctx, chats.NotifyEvent{Preview: "secret"}, s.conv); n.Title != "New" || n.Body != "" {
		t.Fatalf("hidden notification %+v", n)
	}
	p.HidePreviews = false
	for kind, want := range map[chat.Kind]string{chat.File: "[F]", chat.Audio: "[A]", chat.Video: "[V]", chat.Custom: "[C]", chat.Text: ""} {
		if got := p.Texts.of(kind); got != want {
			t.Errorf("text of %d = %q", kind, got)
		}
	}

	// Nobody to notify: the sender alone, muted members, unknown apps, no
	// tokens, a deleted conversation.
	b.targets = nil
	s.members = []chat.Membership{{UserID: "a"}, {UserID: "m", Muted: true}, {UserID: "x", JoinSeq: 1}}
	if err := p.Publish(ctx, msg(t, TopicNotify, event)); err != nil {
		t.Fatal(err)
	}
	if err := p.Publish(ctx, msg(t, TopicNotify, chats.NotifyEvent{App: "other"})); err != nil {
		t.Fatal(err)
	}
	if err := p.Publish(ctx, msg(t, TopicPushRetry, retry{App: "other"})); err != nil {
		t.Fatal(err)
	}
	s.convErr = chat.ErrNotFound
	if err := p.Publish(ctx, msg(t, TopicNotify, event)); err != nil {
		t.Fatal(err)
	}
	if len(b.targets) != 0 {
		t.Fatalf("sent to %v", b.targets)
	}

	// Failures are retried by the relay.
	for name, breakIt := range map[string]func(){
		"conversation": func() { s.convErr = errDown },
		"members":      func() { s.err = errDown },
		"routes":       func() { l.err = errDown },
		"name":         func() { s.nameErr = errDown },
		"targets":      func() { c.err = errDown },
		"badge":        func() { s.badgeEr = errDown },
	} {
		s.convErr, s.err, l.err, s.nameErr, c.err, s.badgeEr = nil, nil, nil, nil, nil, nil
		s.members = members("a", "b")
		breakIt()
		if err := p.Publish(ctx, msg(t, TopicNotify, event)); !errors.Is(err, errDown) {
			t.Errorf("%s failure: %v", name, err)
		}
	}
	s.badgeEr = nil
	p.Stage = func(context.Context, dove.Message) error { return errDown }
	p.MaxAttempts = 0
	if err := p.Publish(ctx, msg(t, TopicNotify, event)); !errors.Is(err, errDown) {
		t.Errorf("stage failure: %v", err)
	}
	if err := p.Publish(ctx, dove.Message{Topic: "x"}); err == nil {
		t.Error("unknown topic")
	}
	if err := p.Publish(ctx, dove.Message{Topic: TopicNotify, Payload: []byte("[")}); err == nil {
		t.Error("bad notify")
	}
	if err := p.Publish(ctx, dove.Message{Topic: TopicPushRetry, Payload: []byte("[")}); err == nil {
		t.Error("bad retry")
	}
	if (&Push{}).now().IsZero() || (&Push{}).logger() == nil {
		t.Error("defaults")
	}
}
