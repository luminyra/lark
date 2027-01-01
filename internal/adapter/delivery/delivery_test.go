package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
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
	"github.com/luminyra/writ"
	"google.golang.org/protobuf/proto"
)

var errDown = errors.New("down")

type delivered struct {
	frame   moor.Frame
	routes  []moor.Route
	targets []moor.Target
}

type router struct {
	got []delivered
	err error
}

func (r *router) Deliver(_ context.Context, f moor.Frame, targets ...moor.Target) error {
	r.got = append(r.got, delivered{f, nil, targets})
	return r.err
}

func (r *router) DeliverRoutes(_ context.Context, f moor.Frame, routes []moor.Route, targets ...moor.Target) error {
	r.got = append(r.got, delivered{f, routes, targets})
	return r.err
}

type store struct {
	members    []chat.Membership
	conv       chat.Conversation
	err        error
	convErr    error
	names      map[string]string
	nameErr    error
	badge      int64
	badgeEr    error
	badgeCalls int
	badgeUsers []string
	message    chat.Message
	messageErr error
	superseded bool

	settings      map[string]chat.NotificationSettings
	settingsErr   error
	settingsCalls int
}

func (s *store) NotificationSettings(context.Context, string, []string) (map[string]chat.NotificationSettings, error) {
	s.settingsCalls++
	return s.settings, s.settingsErr
}

func (s *store) Members(context.Context, int64) ([]chat.Membership, error) { return s.members, s.err }
func (s *store) Conversation(context.Context, string, int64) (chat.Conversation, error) {
	return s.conv, s.convErr
}
func (s *store) UserName(_ context.Context, _, user string) (string, error) {
	return s.names[user], s.nameErr
}
func (s *store) Badges(_ context.Context, _ string, users []string) (map[string]int64, error) {
	s.badgeCalls++
	s.badgeUsers = users
	out := make(map[string]int64)
	for _, u := range users {
		out[u] = s.badge
	}
	return out, s.badgeEr
}

func (s *store) Message(context.Context, int64, int64) (chat.Message, error) {
	return s.message, s.messageErr
}
func (s *store) Superseded(context.Context, int64, int64) (bool, error) { return s.superseded, nil }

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

// staged runs fn in a command's context and maps what it raised as the
// delivery outbox's sink does.
func staged(t *testing.T, fn func(ctx context.Context) error) []dove.Message {
	t.Helper()
	var c writ.Collector
	if err := fn(writ.Collect(t.Context(), &c)); err != nil {
		t.Fatal(err)
	}
	var out []dove.Message
	for _, e := range c.Take() {
		msgs, err := Map(t.Context(), e)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, msgs...)
	}
	return out
}

func TestEventsStageByConversation(t *testing.T) {
	var e Events
	message := chats.MessageEvent{App: "app", Type: chat.Group, Message: chat.Message{ConversationID: 7, Seq: 3}, Session: "s"}
	receipt := chats.ReceiptEvent{ConversationID: 7, UserID: "ada", ReadSeq: 3}
	changes := chats.ChangeEvent{ConversationID: 7, Users: []string{"ada"}}
	msgs := staged(t, func(ctx context.Context) error {
		return errors.Join(e.Message(ctx, message), e.Receipt(ctx, receipt), e.Changes(ctx, changes))
	})
	var topics []string
	for i, m := range msgs {
		want, _ := json.Marshal([]any{message, receipt, changes}[i])
		if m.Key != "c:7" || m.ID != "" || !m.Time.IsZero() || string(m.Payload) != string(want) ||
			len(m.Headers) != 1 || m.Headers[dove.HeaderContentType] != "application/json" {
			t.Errorf("message %d: %+v", i, m)
		}
		topics = append(topics, m.Topic)
	}
	if !slices.Equal(topics, []string{TopicMessage, TopicReceipt, TopicChange}) {
		t.Errorf("topics %v", topics)
	}
	// Outside a command, an event would be lost: it fails instead.
	if err := e.Message(t.Context(), message); !errors.Is(err, ErrNoCommand) {
		t.Errorf("outside a command: %v", err)
	}
	if msgs, err := Map(t.Context(), &writ.EventMeta{Name: "other"}); err != nil || msgs != nil {
		t.Errorf("another event: %v, %v", msgs, err)
	}
}

func TestFrames(t *testing.T) {
	r := &router{}
	s := &store{members: members("a", "b", "c")}
	l := &locator{routes: []moor.Route{
		{User: "app:b", Session: "b1"}, {User: "app:b", Session: "b2", Background: true}, {User: "app:c", Session: "c1"},
		{User: "other:c", Session: "x1"},
	}}
	var staged []dove.Message
	f := &Frames{Router: r, Locator: l, Members: s, FullPushLimit: 2, Metrics: meter.New(nil), Stage: func(_ context.Context, m dove.Message) error {
		staged = append(staged, m)
		return nil
	}}
	ctx := t.Context()

	m := chats.MessageEvent{App: "app", Type: chat.Group, Message: chat.Message{ConversationID: 1, Seq: 5, SenderID: "a"}, Session: "sa", Also: []string{"d"}}
	if err := f.Publish(ctx, msg(t, TopicMessage, m)); err != nil {
		t.Fatal(err)
	}
	got := r.got[0]
	if got.frame.Command != uint32(chatv1.Command_COMMAND_CONVERSATION_NOTICE) || len(got.targets) != 4 || got.targets[0].Except != "sa" {
		t.Fatalf("large group delivery %+v", got)
	}
	// Targets and routes are keyed by app and user, as pier keys them.
	if got.targets[1].User != "app:b" || len(got.routes) != 4 {
		t.Fatalf("targets %+v over routes %+v", got.targets, got.routes)
	}
	if len(staged) != 0 {
		t.Fatalf("staged %+v for an event without notifications", staged)
	}

	// A message that counts is pushed to whoever was not in the
	// foreground of the one lookup that delivered it.
	f.FullPushLimit = 0
	s.members = append(members("a", "b"), chat.Membership{UserID: "late", JoinSeq: 9})
	m.Notify = &chats.NotifyEvent{App: "app", ConversationID: 1, Seq: 5, SenderID: "a", Kind: chat.Text}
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
	if len(staged) != 1 || staged[0].Topic != TopicNotify || staged[0].Key != "c:1" {
		t.Fatalf("staged %+v", staged)
	}
	var n notice
	if err := json.Unmarshal(staged[0].Payload, &n); err != nil {
		t.Fatal(err)
	}
	if n.Seq != 5 || !slices.Equal(n.Foreground, []Session{{"b", "b1"}, {"c", "c1"}}) {
		t.Fatalf("notice %+v", n)
	}

	s.members = members("a", "b")
	if err := f.Publish(ctx, msg(t, TopicReceipt, chats.ReceiptEvent{App: "app", ConversationID: 1, UserID: "a", ReadSeq: 3, At: time.Now()})); err != nil {
		t.Fatal(err)
	}
	if got := r.got[2]; got.frame.Command != uint32(chatv1.Command_COMMAND_READ_RECEIPT) || len(got.targets) != 1 || got.targets[0].User != "app:b" {
		t.Fatalf("receipt %+v", got)
	}
	if err := f.Publish(ctx, msg(t, TopicChange, chats.ChangeEvent{App: "app", Users: []string{"a"}, ConversationID: 1, Type: chat.ChangeRead, Actor: "a", Session: "sa"})); err != nil {
		t.Fatal(err)
	}
	if got := r.got[3]; got.frame.Command != uint32(chatv1.Command_COMMAND_CHANGE_NOTICE) || got.targets[0].Except != "sa" {
		t.Fatalf("change %+v", got)
	}

	// Nothing to deliver.
	count := len(r.got)
	s.members = members("a")
	_ = f.Publish(ctx, msg(t, TopicReceipt, chats.ReceiptEvent{ConversationID: 1, UserID: "a"}))
	_ = f.Publish(ctx, msg(t, TopicChange, chats.ChangeEvent{}))
	s.members = nil
	_ = f.Publish(ctx, msg(t, TopicMessage, chats.MessageEvent{}))
	if len(r.got) != count {
		t.Fatalf("delivered %+v", r.got[count:])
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
	s.err, s.members = nil, members("a", "b")
	l.err = errDown
	if err := f.Publish(ctx, msg(t, TopicMessage, m)); !errors.Is(err, errDown) {
		t.Errorf("locator failure: %v", err)
	}
	l.err, r.err = nil, errDown
	if err := f.Publish(ctx, msg(t, TopicMessage, m)); !errors.Is(err, errDown) {
		t.Errorf("router failure: %v", err)
	}
	r.err = nil
	f.Stage = func(context.Context, dove.Message) error { return errDown }
	if err := f.Publish(ctx, msg(t, TopicMessage, m)); !errors.Is(err, errDown) {
		t.Errorf("stage failure: %v", err)
	}
}

func TestTyping(t *testing.T) {
	r := &router{}
	typing := Typing{Router: r}
	if err := typing.Typing(t.Context(), chats.TypingEvent{App: "app", ConversationID: 1, UserID: "a", Session: "sa", Typing: true, Expires: time.Now(), Users: []string{"a", "b"}}); err != nil {
		t.Fatal(err)
	}
	if err := typing.Typing(t.Context(), chats.TypingEvent{ConversationID: 1, UserID: "a", Users: []string{"b"}}); err != nil {
		t.Fatal(err)
	}
	if len(r.got) != 2 || r.got[0].targets[0].Except != "sa" || r.got[0].targets[1].User != "app:b" {
		t.Fatalf("typing %+v", r.got)
	}
}

type locator struct {
	routes []moor.Route
	err    error
}

func (l *locator) Lookup(context.Context, ...string) ([]moor.Route, error) { return l.routes, l.err }

type cache struct {
	failed  string
	targets map[string][]ward.Target
	err     error
	forgot  []string
}

func (c *cache) Get(_ context.Context, _, user string) ([]ward.Target, error) {
	if user == c.failed && user != "" {
		return nil, errDown
	}
	return c.targets[user], c.err
}

func (c *cache) Forget(_ context.Context, _, user string) error {
	c.forgot = append(c.forgot, user)
	return nil
}

type unregisterer struct {
	got []string
	err error
}

func (u *unregisterer) Unregister(_ context.Context, _, provider, token string) error {
	u.got = append(u.got, provider+":"+token)
	return u.err
}

type sender struct {
	mu       sync.Mutex
	sent     []beam.Notification
	targets  []beam.Target
	statuses map[string]beam.Status
}

func (s *sender) Send(_ context.Context, n beam.Notification, targets ...beam.Target) beam.Results {
	s.mu.Lock()
	defer s.mu.Unlock()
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

// senders are the senders of apps, by ID.
type senders map[string]Sender

func (s senders) Sender(app string) (Sender, error) {
	if s[app] == nil {
		return nil, nil
	}
	return s[app], nil
}

// broken are the senders of apps whose push settings cannot be used.
type broken struct{}

func (broken) Sender(string) (Sender, error) { return nil, errDown }

func newPush(s *store, c *cache, b *sender, u *unregisterer, staged *[]dove.Message) *Push {
	now := time.Unix(1000, 0)
	return &Push{
		Store: s, Targets: c, Ward: u, Senders: senders{"app": b},
		Stage: func(_ context.Context, m dove.Message) error {
			*staged = append(*staged, m)
			return nil
		},
		Texts: Texts{Hidden: "New", Image: "[I]", File: "[F]", Audio: "[A]", Video: "[V]", Custom: "[C]", Sent: "sent", Mention: "[@]"},
		Now:   func() time.Time { return now },
	}
}

// While the push settings of its app cannot be used, a notification waits with
// the relay, up to an hour after its message.
func TestPushWaits(t *testing.T) {
	s := &store{conv: chat.Conversation{ID: 1, Type: chat.Direct}, members: members("a", "b"), message: chat.Message{Content: chat.Content{Text: "edited"}}}
	c := &cache{targets: map[string][]ward.Target{"b": {{Provider: "fcm", Token: "t"}}}}
	b := &sender{}
	var staged []dove.Message
	p := newPush(s, c, b, &unregisterer{}, &staged)
	now := time.Unix(100_000, 0)
	p.Now = func() time.Time { return now }
	p.Senders = broken{}
	event := chats.NotifyEvent{App: "app", ConversationID: 1, Seq: 2, SenderID: "a", Kind: chat.Text, Preview: "first", At: now}
	notify := msg(t, TopicNotify, notice{NotifyEvent: event})
	again := msg(t, TopicPushRetry, retry{Event: &event, App: "app", User: "b", Target: beam.Target{Provider: "fcm", Token: "t"}, Attempt: 2, Notification: beam.Notification{Body: "first"}})
	for _, m := range []dove.Message{notify, again} {
		now = event.At.Add(DefaultMaxWait - time.Second)
		if err := p.Publish(t.Context(), m); !errors.Is(err, ErrWaiting) || len(staged) != 0 {
			t.Errorf("%s: %v, staged %d", m.Topic, err, len(staged))
		}
		now = event.At.Add(DefaultMaxWait)
		if err := p.Publish(t.Context(), m); err != nil {
			t.Errorf("%s after an hour: %v", m.Topic, err)
		}
	}

	// Repaired, each tells of its message as it is then, to who has not read it.
	p.Senders = senders{"app": b}
	now = event.At.Add(10 * time.Minute)
	for _, m := range []dove.Message{notify, again} {
		for name, x := range map[string]struct {
			change func()
			sent   bool
		}{
			"still news":    {func() {}, true},
			"recalled":      {func() { s.message.Recalled = true }, false},
			"gone":          {func() { s.messageErr = chat.ErrMessageNotFound }, false},
			"read":          {func() { s.members[1].ReadSeq = 2 }, false},
			"superseded":    {func() { s.superseded = true }, false},
			"a mention":     {func() { s.superseded, s.message.Content.Mentions = true, []string{"b"} }, true},
			"mention, read": {func() { s.members[1].ReadSeq, s.message.Content.MentionAll = 5, true }, false},
		} {
			s.message, s.messageErr, s.superseded, s.members = chat.Message{Content: chat.Content{Text: "edited"}}, nil, false, members("a", "b")
			x.change()
			b.sent = nil
			if err := p.Publish(t.Context(), m); err != nil || (len(b.sent) == 1) != x.sent {
				t.Errorf("%s, %s: %v, sent %d", m.Topic, name, err, len(b.sent))
			} else if x.sent && !strings.Contains(b.sent[0].Body, "edited") {
				t.Errorf("%s, %s: says %q", m.Topic, name, b.sent[0].Body)
			}
		}
	}
	// One that is not late is not looked up.
	s.messageErr, s.members, b.sent = errDown, members("a", "b"), nil
	now = event.At.Add(time.Second)
	if err := p.Publish(t.Context(), notify); err != nil || len(b.sent) != 1 || !strings.Contains(b.sent[0].Body, "first") {
		t.Errorf("at once: %v, %v", err, b.sent)
	}
	now = event.At.Add(time.Hour)
	if err := p.Publish(t.Context(), notify); !errors.Is(err, errDown) {
		t.Errorf("a failed look at the message: %v", err)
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
	b := &sender{statuses: map[string]beam.Status{"dead": beam.Unregistered, "flaky": beam.Retryable, "broken": beam.Failed}}
	u := &unregisterer{err: errDown}
	var staged []dove.Message
	p := newPush(s, c, b, u, &staged)
	ctx := t.Context()

	event := notice{App: "app", ConversationID: 1, Seq: 2, SenderID: "a", Kind: chat.Image, Foreground: []Session{{"b", "s1"}}}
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
	// The retry is staged for later, and the outbox holds it until then.
	if len(staged) != 1 || staged[0].Topic != TopicPushRetry || !staged[0].DeliverAt.Equal(time.Unix(1002, 0)) {
		t.Fatalf("staged %+v", staged)
	}

	// Then it goes to that token alone.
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
	n := p.notification(chats.NotifyEvent{SenderID: "zed", Kind: chat.Text, Preview: "hi"}, s.conv, "Zed", "b", chat.NotificationSettings{})
	if n.Title != "Team" || n.Body != "Zed: hi" {
		t.Fatalf("group notification %+v", n)
	}
	p.HidePreviews = func(string) bool { return true }
	if n := p.notification(chats.NotifyEvent{Preview: "secret", MentionAll: true}, s.conv, "Zed", "b", chat.NotificationSettings{Preview: chat.PreviewFull}); n.Title != "New" || n.Body != "" {
		t.Fatalf("hidden notification %+v", n)
	}
	p.HidePreviews = nil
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
	if err := p.Publish(ctx, msg(t, TopicNotify, notice{App: "other"})); err != nil {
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
		"name":         func() { s.nameErr = errDown },
		"badge":        func() { s.badgeEr = errDown },
		"settings":     func() { s.settingsErr = errDown },
	} {
		s.convErr, s.err, s.nameErr, c.err, s.badgeEr, s.settingsErr = nil, nil, nil, nil, nil, nil
		s.members = members("a", "b")
		breakIt()
		if err := p.Publish(ctx, msg(t, TopicNotify, event)); !errors.Is(err, errDown) {
			t.Errorf("%s failure: %v", name, err)
		}
	}
	s.convErr, s.err, s.nameErr, c.err, s.badgeEr, s.settingsErr = nil, nil, nil, nil, nil, nil
	p.Stage = func(context.Context, dove.Message) error { return errDown }
	p.MaxAttempts = 0
	// t2 got it: the retry of flaky that cannot be staged is given up
	// rather than sending the whole notification again.
	if err := p.Publish(ctx, msg(t, TopicNotify, event)); err != nil {
		t.Errorf("stage failure after a send: %v", err)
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

// TestPushFailuresDoNotRepeat: a notification that reached anyone is not
// retried as a whole when another recipient fails, and every result of a
// send is acted on even when staging a retry fails.
func TestPushFailuresDoNotRepeat(t *testing.T) {
	s := &store{conv: chat.Conversation{ID: 1, Type: chat.Group}, members: members("a", "b", "c")}
	c := &cache{failed: "c", targets: map[string][]ward.Target{"b": {
		{Provider: "fcm", Token: "flaky"}, {Provider: "fcm", Token: "dead"}, {Provider: "fcm", Token: "ok"},
	}}}
	b := &sender{statuses: map[string]beam.Status{"flaky": beam.Retryable, "dead": beam.Unregistered}}
	u := &unregisterer{}
	var staged []dove.Message
	p := newPush(s, c, b, u, &staged)
	p.Stage = func(context.Context, dove.Message) error { return errDown }
	event := notice{App: "app", ConversationID: 1, Seq: 2, SenderID: "a", Kind: chat.Image}
	// b's ok token got it; staging c's lookup retry and flaky's retry
	// fails. The relay must not send it to b again.
	if err := p.Publish(t.Context(), msg(t, TopicNotify, event)); err != nil {
		t.Fatalf("partial delivery failed the notification: %v", err)
	}
	if !slices.Equal(u.got, []string{"fcm:dead"}) {
		t.Fatalf("unregistered %v after a failed stage", u.got)
	}
	// A notification that reached nobody fails, for the relay to retry.
	c.targets["b"] = []ward.Target{{Provider: "fcm", Token: "flaky"}}
	if err := p.Publish(t.Context(), msg(t, TopicNotify, event)); !errors.Is(err, errDown) {
		t.Fatalf("undelivered notification: %v", err)
	}
	// So does a retry of a token whose next retry cannot be staged: it
	// goes to that token alone.
	if err := p.Publish(t.Context(), msg(t, TopicPushRetry, retry{App: "app", User: "b", Target: beam.Target{Provider: "fcm", Token: "flaky"}, Attempt: 2})); !errors.Is(err, errDown) {
		t.Fatalf("token retry: %v", err)
	}
}

// TestTokenRetryRechecks: a retry to a token reads the recipient's
// membership again, and their badge.
func TestTokenRetryRechecks(t *testing.T) {
	s := &store{conv: chat.Conversation{ID: 1, Type: chat.Group}, members: members("a", "b"), badge: 1}
	c := &cache{targets: map[string][]ward.Target{"b": {{Provider: "fcm", Token: "flaky"}}}}
	b := &sender{statuses: map[string]beam.Status{"flaky": beam.Retryable}}
	var staged []dove.Message
	p := newPush(s, c, b, &unregisterer{}, &staged)
	event := notice{App: "app", ConversationID: 1, Seq: 2, SenderID: "a", Kind: chat.Image}
	if err := p.Publish(t.Context(), msg(t, TopicNotify, event)); err != nil || len(staged) != 1 {
		t.Fatalf("staged %d, %v", len(staged), err)
	}
	retried := staged[0]
	b.statuses, b.sent, b.targets = nil, nil, nil
	s.badge = 7
	if err := p.Publish(t.Context(), retried); err != nil || len(b.sent) != 1 || *b.sent[0].Badge != 7 {
		t.Fatalf("retry sent %+v, %v", b.sent, err)
	}
	for name, change := range map[string]func(){
		"left":  func() { s.members = members("a") },
		"muted": func() { s.members = members("a", "b"); s.members[1].Muted = true },
		"floor": func() { s.members = members("a", "b"); s.members[1].ClearedThrough = 2 },
	} {
		change()
		b.sent = nil
		if err := p.Publish(t.Context(), retried); err != nil || len(b.sent) != 0 {
			t.Errorf("%s: sent %+v, %v", name, b.sent, err)
		}
	}
	s.members = members("a", "b")
	for name, breakIt := range map[string]func(){"members": func() { s.err = errDown }, "badge": func() { s.badgeEr = errDown }} {
		s.err, s.badgeEr = nil, nil
		breakIt()
		if err := p.Publish(t.Context(), retried); !errors.Is(err, errDown) {
			t.Errorf("%s failure: %v", name, err)
		}
	}
	s.err, s.badgeEr = nil, nil
	var r retry
	if err := json.Unmarshal(retried.Payload, &r); err != nil {
		t.Fatal(err)
	}
	r.Event.App = "other"
	if err := p.Publish(t.Context(), msg(t, TopicPushRetry, r)); err == nil {
		t.Error("a retry whose event is of another app")
	}
}

func TestFrameNegativeCommand(t *testing.T) {
	if _, err := Frame(-1, &chatv1.MessagePush{}); err == nil {
		t.Fatalf("negative command: %v", err)
	}
}

func TestMemberRetry(t *testing.T) {
	s := &store{conv: chat.Conversation{ID: 1, Type: chat.Group}, members: members("a", "b", "c", "d")}
	c := &cache{failed: "c", targets: map[string][]ward.Target{}}
	for _, user := range []string{"b", "c", "d"} {
		c.targets[user] = []ward.Target{{Provider: "fcm", Token: user}}
	}
	b := &sender{}
	var staged []dove.Message
	p := newPush(s, c, b, &unregisterer{}, &staged)
	event := notice{App: "app", ConversationID: 1, Seq: 2, SenderID: "a", Kind: chat.Image}
	if err := p.Publish(t.Context(), msg(t, TopicNotify, event)); err != nil || s.badgeCalls != 1 || len(staged) != 1 || len(b.targets) != 2 {
		t.Fatalf("targets %+v staged %d %v", b.targets, len(staged), err)
	}
	c.failed = ""
	if err := p.Publish(t.Context(), staged[0]); err != nil || len(b.targets) != 3 || b.targets[2].Token != "c" {
		t.Fatalf("retry %+v %v", b.targets, err)
	}
}

// TestPushBadges: only the recipients with a device to notify are counted
// unread messages for, and nothing is sent or staged before the counts are
// read, since the relay then retries the whole notification.
func TestPushBadges(t *testing.T) {
	s := &store{conv: chat.Conversation{ID: 1, Type: chat.Group}, members: members("sender", "phone", "none", "open", "voip", "lost"), badge: 3, badgeEr: errDown}
	c := &cache{failed: "lost", targets: map[string][]ward.Target{
		"phone": {{Provider: "fcm", Token: "p"}},
		"open":  {{Provider: "fcm", Token: "o", SessionID: "s"}},
		"voip":  {{Provider: "apns_voip", Token: "v"}},
	}}
	b := &sender{}
	var staged []dove.Message
	p := newPush(s, c, b, &unregisterer{}, &staged)
	m := msg(t, TopicNotify, notice{
		App: "app", ConversationID: 1, Seq: 2, SenderID: "sender", Kind: chat.Text,
		Foreground: []Session{{User: "open", Session: "s"}},
	})
	if err := p.Publish(t.Context(), m); !errors.Is(err, errDown) || len(b.sent) != 0 || len(staged) != 0 {
		t.Fatalf("without badges: sent %d, staged %d, %v", len(b.sent), len(staged), err)
	}
	s.badgeEr = nil
	if err := p.Publish(t.Context(), m); err != nil || len(b.sent) != 1 || *b.sent[0].Badge != 3 || len(staged) != 1 {
		t.Fatalf("sent %+v, staged %d, %v", b.sent, len(staged), err)
	}
	if !slices.Equal(s.badgeUsers, []string{"phone"}) {
		t.Errorf("counted the unread messages of %v, want phone's", s.badgeUsers)
	}
	s.badgeCalls, c.targets = 0, nil
	if err := p.Publish(t.Context(), m); err != nil || s.badgeCalls != 0 {
		t.Errorf("counted unread messages for nobody: %v", err)
	}
}

// TestMentionsReachMutedMembers: a member who muted the conversation hears
// of a message that mentions them, by ID or with everyone, and of no other.
func TestMentionsReachMutedMembers(t *testing.T) {
	s := &store{conv: chat.Conversation{ID: 1, Type: chat.Group}, members: members("a", "b", "c", "d")}
	for i := range s.members[1:] {
		s.members[i+1].Muted = true
	}
	c := &cache{targets: map[string][]ward.Target{}}
	for _, user := range []string{"b", "c", "d"} {
		c.targets[user] = []ward.Target{{Provider: "fcm", Token: user}}
	}
	b := &sender{}
	var staged []dove.Message
	p := newPush(s, c, b, &unregisterer{}, &staged)
	sent := func() []string {
		var out []string
		for _, tg := range b.targets {
			out = append(out, tg.Token)
		}
		slices.Sort(out)
		b.targets = nil
		return out
	}
	for _, tc := range []struct {
		name  string
		event notice
		want  []string
	}{
		{"no mention", notice{App: "app", ConversationID: 1, Seq: 2, SenderID: "a", Kind: chat.Text}, nil},
		{"mentions", notice{App: "app", ConversationID: 1, Seq: 2, SenderID: "a", Kind: chat.Text, Mentions: []string{"c", "agent", "a"}}, []string{"c"}},
		{"everyone", notice{App: "app", ConversationID: 1, Seq: 2, SenderID: "a", Kind: chat.Text, MentionAll: true}, []string{"b", "c", "d"}},
	} {
		if err := p.Publish(t.Context(), msg(t, TopicNotify, tc.event)); err != nil {
			t.Fatal(err)
		}
		if got := sent(); !slices.Equal(got, tc.want) {
			t.Errorf("%s: sent to %v, want %v", tc.name, got, tc.want)
		}
	}
}

type blockedTargets struct {
	*cache
	started chan struct{}
	release chan struct{}
}

func (c blockedTargets) Get(ctx context.Context, _, _ string) ([]ward.Target, error) {
	c.started <- struct{}{}
	select {
	case <-c.release:
		return nil, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func TestBoundedFanout(t *testing.T) {
	s := &store{}
	for i := range 16 {
		s.members = append(s.members, chat.Membership{UserID: fmt.Sprint(i)})
	}
	c := blockedTargets{&cache{}, make(chan struct{}, 16), make(chan struct{})}
	p := newPush(s, c.cache, &sender{}, &unregisterer{}, nil)
	p.Targets = c
	done := make(chan error, 1)
	m := msg(t, TopicNotify, notice{App: "app", Seq: 2})
	go func() { done <- p.Publish(t.Context(), m) }()
	for range 8 {
		select {
		case <-c.started:
		case <-time.After(time.Second):
			close(c.release)
			t.Fatal("fanout stalled")
		}
	}
	select {
	case <-c.started:
		t.Error("more than eight workers")
	case <-time.After(10 * time.Millisecond):
	}
	close(c.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// TestFramesKeepToFloors delivers an edit to members with different
// floors: one who reads the edited message gets its text, one who cleared
// it gets the edit without text, one who cleared the edit itself nothing.
func TestFramesKeepToFloors(t *testing.T) {
	r := &router{}
	s := &store{members: []chat.Membership{
		{UserID: "a", JoinSeq: 1},
		{UserID: "b", JoinSeq: 1},
		{UserID: "c", JoinSeq: 1, ClearedThrough: 4},
		{UserID: "d", JoinSeq: 1, ClearedThrough: 9},
	}}
	f := &Frames{Router: r, Locator: &locator{}, Members: s, Metrics: meter.New(nil)}
	ctx := t.Context()
	edit := chats.MessageEvent{App: "app", Type: chat.Group, Message: chat.Message{
		ConversationID: 1, Seq: 9, SenderID: "a", Kind: chat.Edit, TargetSeq: 3, Content: chat.Content{Text: "secret"},
	}}
	if err := f.Publish(ctx, msg(t, TopicMessage, edit)); err != nil {
		t.Fatal(err)
	}
	if len(r.got) != 2 {
		t.Fatalf("%d deliveries", len(r.got))
	}
	for i, want := range []struct {
		users []string
		text  string
	}{{[]string{"app:a", "app:b"}, "secret"}, {[]string{"app:c"}, ""}} {
		var push chatv1.MessagePush
		if err := proto.Unmarshal(r.got[i].frame.Payload, &push); err != nil {
			t.Fatal(err)
		}
		var users []string
		for _, t := range r.got[i].targets {
			users = append(users, t.User)
		}
		if !slices.Equal(users, want.users) || push.GetMessage().GetText() != want.text || push.GetMessage().GetTargetSeq() != 3 {
			t.Errorf("delivery %d: %v %v", i, users, &push)
		}
	}

	// A reaction to a message below the floor says nothing of it either.
	r.got = nil
	reaction := edit
	reaction.Message.Kind, reaction.Message.Content = chat.React, chat.Content{Reaction: &chat.ReactionChange{Emoji: "👍", Count: 1}}
	if err := f.Publish(ctx, msg(t, TopicMessage, reaction)); err != nil || len(r.got) != 2 {
		t.Fatalf("reaction: %d deliveries, %v", len(r.got), err)
	}
	for i, emoji := range []string{"👍", ""} {
		var push chatv1.MessagePush
		if err := proto.Unmarshal(r.got[i].frame.Payload, &push); err != nil {
			t.Fatal(err)
		}
		if m := push.GetMessage(); m.GetKind() != chatv1.MessageKind_MESSAGE_KIND_REACTION || m.GetTargetSeq() != 3 || m.GetReaction().GetEmoji() != emoji {
			t.Errorf("reaction %d: %v", i, &push)
		}
	}

	// One the event also names gets the full frame alone.
	r.got = nil
	also := edit
	also.Also = []string{"c"}
	if err := f.Publish(ctx, msg(t, TopicMessage, also)); err != nil {
		t.Fatal(err)
	}
	if len(r.got) != 1 || len(r.got[0].targets) != 3 {
		t.Fatalf("with also %+v", r.got)
	}

	// Over the full push limit, everyone below the floor gets the notice.
	r.got = nil
	f.FullPushLimit = 2
	if err := f.Publish(ctx, msg(t, TopicMessage, edit)); err != nil {
		t.Fatal(err)
	}
	if len(r.got) != 1 || len(r.got[0].targets) != 3 {
		t.Fatalf("notices %+v", r.got)
	}
	// Nobody who may read it: nothing is delivered.
	r.got = nil
	s.members = []chat.Membership{{UserID: "d", JoinSeq: 1, ClearedThrough: 9}}
	if err := f.Publish(ctx, msg(t, TopicMessage, edit)); err != nil || len(r.got) != 0 {
		t.Fatalf("%+v, %v", r.got, err)
	}
}

// askedCache records whose targets it was asked for.
type askedCache struct {
	*cache
	asked []string
}

func (c *askedCache) Get(ctx context.Context, app, user string) ([]ward.Target, error) {
	c.asked = append(c.asked, user)
	return c.cache.Get(ctx, app, user)
}

func TestPushSkipsMachines(t *testing.T) {
	s := &store{conv: chat.Conversation{ID: 1, Type: chat.Group, Name: "Team"}, members: members("a", "b", "machine_1", "agent:helper")}
	c := &askedCache{cache: &cache{targets: map[string][]ward.Target{"b": {{SessionID: "s1", Provider: "fcm", Token: "t1"}}}}}
	b := &sender{}
	var staged []dove.Message
	p := newPush(s, nil, b, &unregisterer{}, &staged)
	p.Targets, p.Machines = c, chat.Machines{chat.MachinePrefix, "agent:"}
	// Mentioning a machine does not notify it either.
	event := notice{App: "app", ConversationID: 1, Seq: 2, SenderID: "a", Kind: chat.Text, Mentions: []string{"agent:helper"}}
	if err := p.Publish(t.Context(), msg(t, TopicNotify, event)); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(c.asked, []string{"b"}) || len(b.targets) != 1 || b.targets[0].Token != "t1" {
		t.Fatalf("asked for %v, sent to %v", c.asked, b.targets)
	}
}

func TestStreamFrames(t *testing.T) {
	r := &router{}
	s := &store{members: members("a", "b", "c")}
	l := &locator{routes: []moor.Route{{User: "app:b", Session: "b1"}, {User: "app:c", Session: "c1"}, {User: "app:a", Session: "a2"}}}
	f := &Frames{Router: r, Locator: l, Members: s, FullPushLimit: 3, Metrics: meter.New(nil)}
	ctx := t.Context()
	expires := time.Unix(2000, 0).UTC()
	st := chat.Stream{ID: 9, ConversationID: 1, SenderID: "a", ClientMsgID: "s1", State: chat.StreamActive, NextIndex: 2, ExpiresAt: expires}

	e := chats.StreamEvent{App: "app", Type: chat.Group, Session: "a1", Stream: st, Delta: &chats.StreamDelta{Index: 1, Text: "lo", Replace: true}}
	if err := f.Publish(ctx, msg(t, TopicStream, e)); err != nil {
		t.Fatal(err)
	}
	got := r.got[0]
	var delta chatv1.StreamDelta
	if err := proto.Unmarshal(got.frame.Payload, &delta); err != nil || got.frame.Command != uint32(chatv1.Command_COMMAND_STREAM_DELTA) {
		t.Fatalf("delta frame %+v: %v", got.frame, err)
	}
	if delta.GetStreamId() != 9 || delta.GetConversationId() != 1 || delta.GetSenderId() != "a" || delta.GetIndex() != 1 || delta.GetText() != "lo" ||
		!delta.GetReplace() || !delta.GetExpireTime().AsTime().Equal(expires) {
		t.Fatalf("delta %v", &delta)
	}
	// Every member, the sender's other sessions included, but the session
	// that appended.
	if len(got.targets) != 3 || got.targets[0].User != "app:a" || got.targets[0].Except != "a1" {
		t.Fatalf("targets %+v", got.targets)
	}

	e.Delta, e.Stream.State, e.Stream.Seq = nil, chat.StreamFinished, 7
	if err := f.Publish(ctx, msg(t, TopicStream, e)); err != nil {
		t.Fatal(err)
	}
	var notice chatv1.StreamNotice
	if err := proto.Unmarshal(r.got[1].frame.Payload, &notice); err != nil || r.got[1].frame.Command != uint32(chatv1.Command_COMMAND_STREAM_NOTICE) {
		t.Fatalf("notice frame: %v", err)
	}
	if n := notice.GetStream(); n.GetStreamId() != 9 || n.GetState() != chatv1.StreamState_STREAM_STATE_FINISHED || n.GetSeq() != 7 || n.GetClientMsgId() != "s1" {
		t.Fatalf("notice %v", &notice)
	}

	// A larger conversation gets the start and end of a stream, not its
	// deltas.
	count := len(r.got)
	s.members = members("a", "b", "c", "d")
	e.Delta = &chats.StreamDelta{Index: 2, Text: "!"}
	if err := f.Publish(ctx, msg(t, TopicStream, e)); err != nil || len(r.got) != count {
		t.Fatalf("a delta to a large group: %v, %d", err, len(r.got)-count)
	}
	e.Delta = nil
	if err := f.Publish(ctx, msg(t, TopicStream, e)); err != nil || len(r.got) != count+1 {
		t.Fatalf("a notice to a large group: %v", err)
	}
	s.members = nil
	if err := f.Publish(ctx, msg(t, TopicStream, e)); err != nil || len(r.got) != count+1 {
		t.Fatalf("no members: %v", err)
	}
	if err := f.Publish(ctx, dove.Message{Topic: TopicStream, Payload: []byte("{")}); err == nil {
		t.Error("bad payload")
	}
	s.err = errDown
	if err := f.Publish(ctx, msg(t, TopicStream, e)); !errors.Is(err, errDown) {
		t.Errorf("store failure: %v", err)
	}

	if out := staged(t, func(ctx context.Context) error { return (Events{}).Stream(ctx, e) }); len(out) != 1 || out[0].Topic != TopicStream || out[0].Key != "c:1" {
		t.Errorf("staged %+v", out)
	}
}
