//go:build integration

package chats_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/lark/internal/adapter/persistence"
	"github.com/luminyra/lark/internal/adapter/persistence/migrations"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/wake"
)

// openDB returns a database of the test's own, with lark's tables.
func openDB(t testing.TB) *cask.DB {
	t.Helper()
	db := casktest.Open(t, "LARK_TEST_DATABASE_URL", migrations.FS)
	if _, err := db.Exec(t.Context(), `INSERT INTO apps (app_id, enabled, settings, revision, created_at, updated_at)
		SELECT id, true, '{}', 1, now(), now() FROM unnest(ARRAY['app', 'other']) id`); err != nil {
		t.Fatal(err)
	}
	return db
}

// Nothing begins in an app that was deleted a moment ago, as a replica that has
// not heard of it yet would have it.
func TestAppGone(t *testing.T) {
	fx := setup(t, nil)
	if _, err := fx.db.Exec(t.Context(), "DELETE FROM apps WHERE app_id = 'app'"); err != nil {
		t.Fatal(err)
	}
	ada := caller("ada")
	_, direct := fx.svc.CreateDirect(t.Context(), ada, "bob")
	_, _, first := fx.svc.Send(t.Context(), ada, chats.SendInput{PeerID: "bob", Draft: text("m1", "hi")})
	_, group := fx.svc.CreateGroup(t.Context(), ada, chats.GroupInput{Name: "g", ClientGroupID: "c1"})
	_, _, access := fx.svc.SetDirectAccess(t.Context(), chats.Admin{App: "app"}, "ada", "bob", true, 1)
	for what, err := range map[string]error{"a conversation": direct, "a first message": first, "a group": group, "a decision": access} {
		wantErr(t, what, err, chat.ErrAppGone)
	}
	n, err := fx.db.Get[int](t.Context(), "SELECT (SELECT count(*) FROM conversations) + (SELECT count(*) FROM client_groups) + (SELECT count(*) FROM direct_access)")
	if err != nil || n != 0 {
		t.Errorf("%d rows of an app that is gone, %v", n, err)
	}
}

var errInjected = errors.New("injected failure")

// injector fails the at-th call it sees, counting from 1, while it is
// armed.
type injector struct {
	mu    sync.Mutex
	armed bool
	calls int
	at    int
}

func (f *injector) fail() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.armed {
		return nil
	}
	f.calls++
	if f.calls == f.at {
		return errInjected
	}
	return nil
}

func (f *injector) arm(at int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.armed, f.calls, f.at = true, 0, at
}

func (f *injector) disarm() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.armed = false
}

type ids struct {
	mu   sync.Mutex
	last int64
	f    *injector
}

func (i *ids) Next() (int64, error) {
	if err := i.f.fail(); err != nil {
		return 0, err
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	i.last++
	return i.last, nil
}

// events records what the use cases stage.
type events struct {
	mu       sync.Mutex
	f        *injector
	messages []chats.MessageEvent
	receipts []chats.ReceiptEvent
	changes  []chats.ChangeEvent
	notices  []chats.NotifyEvent
	typing   []chats.TypingEvent
	streams  []chats.StreamEvent
	forgot   []string
}

func (e *events) Message(_ context.Context, m chats.MessageEvent) error {
	if err := e.f.fail(); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.messages = append(e.messages, m)
	if m.Notify != nil {
		e.notices = append(e.notices, *m.Notify)
	}
	return nil
}

func (e *events) Receipt(_ context.Context, r chats.ReceiptEvent) error {
	if err := e.f.fail(); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.receipts = append(e.receipts, r)
	return nil
}

func (e *events) Changes(_ context.Context, c chats.ChangeEvent) error {
	if err := e.f.fail(); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.changes = append(e.changes, c)
	return nil
}

func (e *events) Typing(_ context.Context, t chats.TypingEvent) error {
	if err := e.f.fail(); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.typing = append(e.typing, t)
	return nil
}

func (e *events) Stream(_ context.Context, st chats.StreamEvent) error {
	if err := e.f.fail(); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.streams = append(e.streams, st)
	return nil
}

func (e *events) Forget(_ context.Context, app, user string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.forgot = append(e.forgot, app+"/"+user)
	return nil
}

type limiter struct{ allow bool }

func (l *limiter) Allow(context.Context, string) bool { return l.allow }

func (l *limiter) AllowAt(context.Context, string, chats.Rate) bool { return l.allow }

type wordFilter struct{}

func (wordFilter) Check(text string) (string, error) {
	if strings.Contains(text, "bad") {
		return "", chat.ErrRejected
	}
	return strings.ReplaceAll(text, "darn", "****"), nil
}

type bucket struct {
	f *injector
	// lost are keys for which nothing was uploaded.
	lost map[string]bool
	// stored counts how often each key was stored.
	stored *sync.Map
	// slow is how long storing takes.
	slow time.Duration
}

func (b bucket) Stored(_ context.Context, key string) (bool, error) {
	if err := b.f.fail(); err != nil {
		return false, err
	}
	_, ok := b.stored.Load(key)
	return ok, nil
}

func (b bucket) Store(_ context.Context, key string) error {
	if err := b.f.fail(); err != nil {
		return err
	}
	if b.lost[key] {
		return chat.ErrNotFound
	}
	time.Sleep(b.slow)
	n, _ := b.stored.LoadOrStore(key, new(atomic.Int32))
	n.(*atomic.Int32).Add(1)
	return nil
}

func (b bucket) DeletePending(_ context.Context, before time.Time) (int, error) {
	if err := b.f.fail(); err != nil {
		return 0, err
	}
	if age := time.Since(before); age < 7*24*time.Hour || age > 8*24*time.Hour {
		return 0, fmt.Errorf("deletes uploads after %v", age)
	}
	return 1, nil
}

func (b bucket) PresignPut(key string, size int64, contentType string) (chats.Upload, error) {
	if err := b.f.fail(); err != nil {
		return chats.Upload{}, err
	}
	return chats.Upload{Key: key, Method: "PUT", URL: "https://bucket/" + key}, nil
}

func (b bucket) PresignPost(key string, size int64, contentType string) (chats.Upload, error) {
	if err := b.f.fail(); err != nil {
		return chats.Upload{}, err
	}
	return chats.Upload{Key: key, Method: "POST", URL: "https://bucket/", Fields: map[string]string{"key": key}}, nil
}

func (b bucket) PresignGet(key, contentType string) (string, time.Time, error) {
	if err := b.f.fail(); err != nil {
		return "", time.Time{}, err
	}
	if contentType != "" {
		key += "?type=" + contentType
	}
	return "https://bucket/" + key, time.Now(), nil
}

// recorder records in a real audit log.
type recorder struct {
	*wake.Recorder
	f *injector
}

func (r recorder) Record(ctx context.Context, e wake.Event) (wake.Event, error) {
	if err := r.f.fail(); err != nil {
		return wake.Event{}, err
	}
	return r.Recorder.Record(ctx, e)
}

func newRecorder(t *testing.T, db *cask.DB, f *injector) recorder {
	t.Helper()
	store, err := wake.NewSQL(db, wake.SQLConfig{Table: "lark_audit"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := wake.New(store, wake.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return recorder{r, f}
}

type fixture struct {
	db     *cask.DB
	audit  recorder
	svc    *chats.Service
	store  chats.Store
	f      *injector
	events *events
	limit  *limiter
}

// served are the apps that lark serves in these tests: app, and any other ID with
// the same rules, but for other where a test gives it its own.
type served struct {
	app chats.App
	// plain, when set, is the other app.
	plain *chats.App
}

func (s *served) App(id string) chats.App {
	if id == "other" && s.plain != nil {
		return *s.plain
	}
	return s.app
}

func (s *served) IDs() []string { return []string{"app"} }

// serving returns an app that restricts little.
func serving() *served {
	return &served{app: chats.App{Rules: chats.Rules{
		DirectReceipts: true, GroupReceipts: true, ModeratorsRecall: true, RecallWindow: time.Hour, EditWindow: time.Hour,
		Groups:    chat.GroupRules{MaxMembers: 5},
		Reactions: chats.ReactionRules{ReactionLimits: chat.ReactionLimits{MaxPerUser: 10, MaxEmojis: 50}},
	}}}
}

// rules returns the app of o, for a test to change.
func rules(o *chats.Options) *chats.App { return &o.Apps.(*served).app }

func setup(t *testing.T, change func(*chats.Options)) *fixture {
	t.Helper()
	f := &injector{}
	ev := &events{f: f}
	limit := &limiter{allow: true}
	db := openDB(t)
	store, audit := persistence.New(db), newRecorder(t, db, f)
	app := serving()
	app.app.Filter = wordFilter{}
	o := chats.Options{
		Audit: audit, Apps: app,
		Store: faultyStore{next: store, f: f},
		IDs:   &ids{f: f}, Events: ev, Typing: ev, PushTargets: ev, SendLimit: limit, TypingLimit: limit,
		Storage: bucket{f: f, stored: new(sync.Map)},
		Uploads: chats.UploadRules{chat.Image: {MaxSize: 100, ContentTypes: []string{"image/*"}}, chat.File: {MaxSize: 100}},
		Defaults: chats.UserLimits{
			Send: chats.Rate{Max: 1, Window: time.Second}, Typing: chats.Rate{Max: 1, Window: time.Second},
			Search: chats.Rate{Max: 1, Window: time.Second}, Report: chats.Rate{Max: 1, Window: time.Second},
			Uploads: chats.UploadQuota{Uploads: 1000, Bytes: 100_000},
		},
		LargeGroup: 4, AnonymizeDeleted: true,
	}
	if change != nil {
		change(&o)
	}
	svc, err := chats.New(o)
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{db: db, audit: audit, svc: svc, store: store, f: f, events: ev, limit: limit}
}

// faults runs op with a failure at each call in turn, until it succeeds,
// and checks that each failure is returned. Every op runs in transactions
// or reads, so a failed run leaves nothing behind.
func (fx *fixture) faults(t *testing.T, name string, op func() error) {
	t.Helper()
	defer fx.f.disarm()
	for at := 1; ; at++ {
		fx.f.arm(at)
		err := op()
		if err == nil {
			return
		}
		if !errors.Is(err, errInjected) {
			t.Fatalf("%s with a failure at call %d: %v", name, at, err)
		}
		if at > 200 {
			t.Fatalf("%s never succeeds", name)
		}
	}
}

func caller(user string) chats.Caller {
	return chats.Caller{App: "app", User: user, Session: "s-" + user}
}

func text(id, s string) chat.Draft {
	return chat.Draft{ClientMsgID: id, Kind: chat.Text, Content: chat.Content{Text: s}}
}

func wantErr(t *testing.T, what string, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("%s: %v, want %v", what, err, want)
	}
}

func TestUseCasesSurviveFailures(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()
	alice, bob, carol, dave := caller("alice"), caller("bob"), caller("carol"), caller("dave")

	var direct chat.View
	fx.faults(t, "CreateDirect", func() (err error) {
		direct, err = fx.svc.CreateDirect(ctx, alice, "bob")
		return err
	})
	var sent chat.Message
	fx.faults(t, "Send", func() (err error) {
		sent, _, err = fx.svc.Send(ctx, alice, chats.SendInput{ConversationID: direct.Conversation.ID, Draft: text("m1", "hello")})
		return err
	})
	fx.faults(t, "Send to a peer", func() (err error) {
		_, _, err = fx.svc.Send(ctx, carol, chats.SendInput{PeerID: "alice", Draft: text("m1", "hi")})
		return err
	})
	fx.faults(t, "Pull", func() error {
		_, err := fx.svc.Pull(ctx, bob, direct.Conversation.ID, 0, 0, true)
		return err
	})
	fx.faults(t, "MarkRead", func() error {
		_, _, err := fx.svc.MarkRead(ctx, bob, direct.Conversation.ID, sent.Seq)
		return err
	})
	fx.faults(t, "Typing", func() error { return fx.svc.Typing(ctx, bob, direct.Conversation.ID, true) })
	fx.faults(t, "Edit", func() error {
		_, err := fx.svc.Edit(ctx, alice, direct.Conversation.ID, sent.Seq, chats.EditInput{Text: "hello!"})
		return err
	})
	fx.faults(t, "Recall", func() error {
		_, err := fx.svc.Recall(ctx, alice, direct.Conversation.ID, sent.Seq)
		return err
	})

	var group chat.View
	fx.faults(t, "CreateGroup", func() (err error) {
		group, err = fx.svc.CreateGroup(ctx, alice, chats.GroupInput{Name: "Team", AvatarKey: "app/avatars/x", MemberIDs: []string{"bob", "carol"}})
		return err
	})
	id := group.Conversation.ID
	fx.faults(t, "Get", func() error { _, err := fx.svc.Get(ctx, bob, id); return err })
	fx.faults(t, "List", func() error { _, _, err := fx.svc.List(ctx, bob, 1, ""); return err })
	fx.faults(t, "ListMembers", func() error { _, _, err := fx.svc.ListMembers(ctx, bob, id, 1, ""); return err })
	fx.faults(t, "AddMembers", func() error { _, err := fx.svc.AddMembers(ctx, alice, id, []string{"dave"}); return err })
	name := "Renamed"
	fx.faults(t, "UpdateGroup", func() error { _, err := fx.svc.UpdateGroup(ctx, alice, id, &name, nil); return err })
	fx.faults(t, "SetRole", func() error { return fx.svc.SetRole(ctx, alice, id, "bob", chat.Admin) })
	fx.faults(t, "SetMuted", func() error { return fx.svc.SetMuted(ctx, carol, id, true) })
	fx.faults(t, "Hide", func() error { return fx.svc.Hide(ctx, carol, id) })
	fx.faults(t, "Unhide", func() error { return fx.svc.Unhide(ctx, carol, id) })
	fx.faults(t, "Send in a group", func() error {
		_, _, err := fx.svc.Send(ctx, dave, chats.SendInput{ConversationID: id, Draft: text("d1", "hi all")})
		return err
	})
	fx.faults(t, "MarkRead in a group", func() error { _, _, err := fx.svc.MarkRead(ctx, carol, id, 0); return err })
	fx.faults(t, "RemoveMember", func() error { return fx.svc.RemoveMember(ctx, bob, id, "dave") })
	fx.faults(t, "Transfer", func() error { return fx.svc.Transfer(ctx, alice, id, "carol") })
	fx.faults(t, "Leave", func() error { return fx.svc.Leave(ctx, carol, id) })
	fx.faults(t, "CreateUpload", func() error {
		_, err := fx.svc.CreateUpload(ctx, bob, chats.UploadInput{ConversationID: id, Kind: chat.Image, ContentType: "image/png", Size: 10})
		return err
	})
	key := fmt.Sprintf("app/%d/x", id)
	if _, _, err := fx.svc.Send(ctx, bob, chats.SendInput{ConversationID: id, ClientMsgID: "image", Kind: chat.Image, Content: chat.Content{Attachment: &chat.Attachment{Key: key}}}); err != nil {
		t.Fatal(err)
	}
	fx.faults(t, "DownloadURL", func() error {
		_, _, err := fx.svc.DownloadURL(ctx, bob, id, key)
		return err
	})
	var cursor string
	fx.faults(t, "Sync from nothing", func() error {
		r, err := fx.svc.Sync(ctx, bob, "", 0)
		cursor = r.Cursor
		return err
	})
	fx.faults(t, "Sync", func() error { _, err := fx.svc.Sync(ctx, bob, cursor, 1); return err })
	fx.faults(t, "UserChanged", func() error { return fx.svc.UserChanged(ctx, "app", "bob", "Bob", time.Now()) })
	fx.faults(t, "Housekeep", func() error { return fx.svc.Housekeep(ctx) })
	fx.faults(t, "DeletePendingUploads", func() error { return fx.svc.DeletePendingUploads(ctx) })
	fx.faults(t, "UserDeleted", func() error { return fx.svc.UserDeleted(ctx, "app", "alice", time.Now()) })
	fx.faults(t, "Disband", func() error { return fx.svc.Disband(ctx, bob, id) })
	if len(fx.events.forgot) == 0 {
		t.Error("deleting a user forgot no push tokens")
	}
}

func TestNumbersHaveNoGaps(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()
	alice, bob := caller("alice"), caller("bob")
	// Every failed attempt rolls back the number it took.
	var direct chat.View
	fx.faults(t, "CreateDirect", func() (err error) {
		direct, err = fx.svc.CreateDirect(ctx, alice, "bob")
		return err
	})
	for i := range 3 {
		fx.faults(t, "Send", func() error {
			_, _, err := fx.svc.Send(ctx, alice, chats.SendInput{ConversationID: direct.Conversation.ID, Draft: text(fmt.Sprint(i), "x")})
			return err
		})
	}
	for range 2 {
		fx.faults(t, "CreateGroup", func() error {
			_, err := fx.svc.CreateGroup(ctx, alice, chats.GroupInput{Name: "Team", MemberIDs: []string{"bob"}})
			return err
		})
	}
	messages, err := fx.store.Messages(ctx, direct.Conversation.ID, 1, 0, 10, false)
	if err != nil {
		t.Fatal(err)
	}
	for i, m := range messages {
		if m.Seq != int64(i+1) {
			t.Fatalf("message %d has seq %d", i, m.Seq)
		}
	}
	if len(messages) != 3 {
		t.Fatalf("%d messages", len(messages))
	}
	changes, err := fx.store.Changes(ctx, "app", bob.User, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range changes {
		if c.Seq != int64(i+1) {
			t.Fatalf("change %d of bob has seq %d", i, c.Seq)
		}
	}
	if last, err := fx.store.LastChange(ctx, "app", bob.User); err != nil || last != int64(len(changes)) || last < 2 {
		t.Fatalf("last change %d, %v, of %d", last, err, len(changes))
	}
	if _, err := fx.store.NextSeq(ctx, -1); !errors.Is(err, chat.ErrNotFound) {
		t.Fatalf("next seq of no conversation: %v", err)
	}
}

func TestRefusals(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()
	alice, bob, carol := caller("alice"), caller("bob"), caller("carol")
	_, err := fx.svc.CreateDirect(ctx, alice, "alice")
	wantErr(t, "direct with oneself", err, chat.ErrInvalid)
	_, err = fx.svc.CreateDirect(ctx, alice, "")
	wantErr(t, "direct without a peer", err, chat.ErrInvalid)
	direct, err := fx.svc.CreateDirect(ctx, alice, "bob")
	if err != nil {
		t.Fatal(err)
	}
	again, err := fx.svc.CreateDirect(ctx, bob, "alice")
	if err != nil || again.Conversation.ID != direct.Conversation.ID || again.Member.UserID != "bob" {
		t.Fatalf("the pair's conversation again: %+v, %v", again, err)
	}
	d := direct.Conversation.ID

	_, _, err = fx.svc.Send(ctx, alice, chats.SendInput{Draft: text("x", "x")})
	wantErr(t, "send nowhere", err, chat.ErrInvalid)
	_, _, err = fx.svc.Send(ctx, alice, chats.SendInput{PeerID: "alice", Draft: text("x", "x")})
	wantErr(t, "send to oneself", err, chat.ErrInvalid)
	_, _, err = fx.svc.Send(ctx, alice, chats.SendInput{ConversationID: d, Draft: text("x", "bad word")})
	wantErr(t, "filtered", err, chat.ErrRejected)
	_, _, err = fx.svc.Send(ctx, alice, chats.SendInput{ConversationID: d, ClientMsgID: "x", Kind: chat.Text})
	wantErr(t, "empty", err, chat.ErrInvalid)
	_, _, err = fx.svc.Send(ctx, carol, chats.SendInput{ConversationID: d, Draft: text("x", "x")})
	wantErr(t, "stranger sends", err, chat.ErrNotMember)
	_, _, err = fx.svc.Send(ctx, chats.Caller{App: "other", User: "alice"}, chats.SendInput{ConversationID: d, Draft: text("x", "x")})
	wantErr(t, "other app sends", err, chat.ErrNotFound)
	fx.limit.allow = false
	_, _, err = fx.svc.Send(ctx, alice, chats.SendInput{ConversationID: d, Draft: text("x", "x")})
	wantErr(t, "limited send", err, chat.ErrRateLimited)
	_, err = fx.svc.Recall(ctx, alice, d, 1)
	wantErr(t, "limited recall", err, chat.ErrRateLimited)
	fx.limit.allow = true

	m, _, err := fx.svc.Send(ctx, alice, chats.SendInput{ConversationID: d, Draft: text("m1", "one")})
	if err != nil {
		t.Fatal(err)
	}
	_, err = fx.svc.Recall(ctx, alice, d, 0)
	wantErr(t, "recall seq 0", err, chat.ErrInvalid)
	_, err = fx.svc.Recall(ctx, alice, 0, 1)
	wantErr(t, "recall without a conversation", err, chat.ErrInvalid)
	_, err = fx.svc.Edit(ctx, alice, d, m.Seq, chats.EditInput{Text: ""})
	wantErr(t, "edit to nothing", err, chat.ErrInvalid)
	_, err = fx.svc.Edit(ctx, alice, d, m.Seq, chats.EditInput{Text: "bad"})
	wantErr(t, "edit to a filtered word", err, chat.ErrRejected)
	_, err = fx.svc.Recall(ctx, bob, d, m.Seq)
	wantErr(t, "recall the peer's", err, chat.ErrForbidden)
	_, err = fx.svc.Pull(ctx, alice, d, 0, -1, false)
	wantErr(t, "negative limit", err, chat.ErrInvalid)
	_, _, err = fx.svc.MarkRead(ctx, alice, d, -1)
	wantErr(t, "negative read", err, chat.ErrInvalid)
	err = fx.svc.Typing(ctx, carol, d, true)
	wantErr(t, "stranger types", err, chat.ErrNotMember)
	// Beyond the typing limit, notices are dropped before any lookup.
	fx.limit.allow = false
	typed := len(fx.events.typing)
	if err := fx.svc.Typing(ctx, carol, d, true); err != nil {
		t.Errorf("limited stranger types: %v", err)
	}
	if err := fx.svc.Typing(ctx, bob, d, true); err != nil || len(fx.events.typing) != typed {
		t.Errorf("limited typing told %d, %v", len(fx.events.typing)-typed, err)
	}
	fx.limit.allow = true

	// Group refusals.
	_, err = fx.svc.CreateGroup(ctx, alice, chats.GroupInput{Name: " "})
	wantErr(t, "nameless group", err, chat.ErrInvalid)
	_, err = fx.svc.CreateGroup(ctx, alice, chats.GroupInput{Name: "x", AvatarKey: "app/1/x"})
	wantErr(t, "avatar of a conversation", err, chat.ErrInvalid)
	_, err = fx.svc.CreateGroup(ctx, alice, chats.GroupInput{Name: "x", MemberIDs: []string{"1", "2", "3", "4", "5"}})
	wantErr(t, "group too large", err, chat.ErrGroupFull)
	_, err = fx.svc.CreateGroup(ctx, alice, chats.GroupInput{Name: "x", MemberIDs: []string{"a b"}})
	wantErr(t, "bad member", err, chat.ErrInvalid)
	g, err := fx.svc.CreateGroup(ctx, alice, chats.GroupInput{Name: "Team", MemberIDs: []string{"bob"}})
	if err != nil {
		t.Fatal(err)
	}
	id := g.Conversation.ID
	_, err = fx.svc.AddMembers(ctx, alice, d, []string{"x"})
	wantErr(t, "add to a direct conversation", err, chat.ErrNotGroup)
	_, err = fx.svc.AddMembers(ctx, alice, id, nil)
	wantErr(t, "add nobody", err, chat.ErrInvalid)
	added, err := fx.svc.AddMembers(ctx, alice, id, []string{"bob"})
	if err != nil || len(added) != 0 {
		t.Fatalf("add a member again: %v, %v", added, err)
	}
	_, err = fx.svc.AddMembers(ctx, alice, id, []string{"1", "2", "3", "4"})
	wantErr(t, "add too many", err, chat.ErrGroupFull)
	_, err = fx.svc.UpdateGroup(ctx, bob, id, nil, nil)
	wantErr(t, "member renames", err, chat.ErrForbidden)
	bad := ""
	_, err = fx.svc.UpdateGroup(ctx, alice, id, &bad, nil)
	wantErr(t, "empty name", err, chat.ErrInvalid)
	err = fx.svc.RemoveMember(ctx, alice, id, "alice")
	wantErr(t, "remove oneself", err, chat.ErrInvalid)
	err = fx.svc.RemoveMember(ctx, alice, id, "")
	wantErr(t, "remove nobody", err, chat.ErrInvalid)
	err = fx.svc.RemoveMember(ctx, bob, id, "alice")
	wantErr(t, "member removes the owner", err, chat.ErrForbidden)
	err = fx.svc.RemoveMember(ctx, alice, id, "zed")
	wantErr(t, "remove a stranger", err, chat.ErrNotMember)
	err = fx.svc.SetRole(ctx, alice, id, "bob", chat.Owner)
	wantErr(t, "make an owner", err, chat.ErrInvalid)
	err = fx.svc.SetRole(ctx, alice, id, "alice", chat.Admin)
	wantErr(t, "own role", err, chat.ErrForbidden)
	err = fx.svc.Transfer(ctx, bob, id, "alice")
	wantErr(t, "member transfers", err, chat.ErrForbidden)
	err = fx.svc.Transfer(ctx, alice, id, "alice")
	wantErr(t, "transfer to oneself", err, chat.ErrInvalid)
	err = fx.svc.Transfer(ctx, alice, id, "zed")
	wantErr(t, "transfer to a stranger", err, chat.ErrNotMember)
	err = fx.svc.Disband(ctx, bob, id)
	wantErr(t, "member disbands", err, chat.ErrForbidden)
	err = fx.svc.Leave(ctx, alice, d)
	wantErr(t, "leave a direct conversation", err, chat.ErrNotGroup)
	_, _, err = fx.svc.List(ctx, alice, 0, "%%%")
	wantErr(t, "bad page token", err, chat.ErrInvalid)
	_, _, err = fx.svc.List(ctx, alice, -1, "")
	wantErr(t, "negative page size", err, chat.ErrInvalid)
	_, _, err = fx.svc.ListMembers(ctx, alice, id, 0, "%%%")
	wantErr(t, "bad member token", err, chat.ErrInvalid)

	// Pages of conversations.
	views, next, err := fx.svc.List(ctx, alice, 1, "")
	if err != nil || len(views) != 1 || next == "" {
		t.Fatalf("first page: %v %q %v", views, next, err)
	}
	views, next, err = fx.svc.List(ctx, alice, 1, next)
	if err != nil || len(views) != 1 || next != "" {
		t.Fatalf("second page: %v %q %v", views, next, err)
	}

	// Uploads.
	_, err = fx.svc.CreateUpload(ctx, alice, chats.UploadInput{ConversationID: id, Kind: chat.Text})
	wantErr(t, "upload text", err, chat.ErrInvalid)
	_, err = fx.svc.CreateUpload(ctx, alice, chats.UploadInput{ConversationID: id, Kind: chat.Image, ContentType: "image/png", Size: 101})
	wantErr(t, "upload too large", err, chat.ErrUploadRefused)
	for kind, contentType := range map[chat.Kind]string{chat.File: "text/html", chat.Image: "image/svg+xml"} {
		_, err = fx.svc.CreateUpload(ctx, alice, chats.UploadInput{ConversationID: id, Kind: kind, ContentType: contentType, Size: 1})
		wantErr(t, contentType, err, chat.ErrUploadRefused)
	}
	_, err = fx.svc.CreateUpload(ctx, alice, chats.UploadInput{ConversationID: id, Kind: chat.Video, ContentType: "video/mp4", Size: 1})
	wantErr(t, "upload without a rule", err, chat.ErrUploadRefused)
	_, err = fx.svc.CreateUpload(ctx, alice, chats.UploadInput{ConversationID: -1, Kind: chat.Image, ContentType: "image/png", Size: 1})
	wantErr(t, "negative conversation", err, chat.ErrInvalid)
	_, err = fx.svc.CreateUpload(ctx, alice, chats.UploadInput{Kind: chat.File, ContentType: "text/plain", Size: 1})
	wantErr(t, "file without a conversation", err, chat.ErrInvalid)
	u, err := fx.svc.CreateUpload(ctx, alice, chats.UploadInput{Kind: chat.Image, ContentType: "image/png", Size: 1, Post: true})
	if err != nil || u.Method != http.MethodPost || !strings.HasPrefix(u.Key, "app/avatars/") {
		t.Fatalf("avatar upload %+v, %v", u, err)
	}
	_, _, err = fx.svc.DownloadURL(ctx, alice, id, "app/2/x")
	wantErr(t, "foreign download", err, chat.ErrInvalid)

	// Sync refusals.
	_, err = fx.svc.Sync(ctx, alice, "1.!!!", 0)
	wantErr(t, "bad cursor", err, chat.ErrInvalidCursor)
	_, err = fx.svc.Sync(ctx, alice, "", -1)
	wantErr(t, "negative sync limit", err, chat.ErrInvalid)
}

// TestUploadQuota gives each user of each app so many uploads and bytes a day,
// also when they ask for many at once.
func TestUploadQuota(t *testing.T) {
	clk := newClock()
	fx := setup(t, func(o *chats.Options) {
		o.Now, o.Defaults.Uploads.Uploads = clk.now, 5
		rules(o).Limits.DailyBytes = new(int64(250)) // the app's own, beside the configuration's.
	})
	ctx := t.Context()
	ask := func(who chats.Caller, size int64) error {
		_, err := fx.svc.CreateUpload(ctx, who, chats.UploadInput{Kind: chat.Image, ContentType: "image/png", Size: size})
		return err
	}
	given := func(size int64, times int) (n int) {
		var mu sync.Mutex
		var wg sync.WaitGroup
		for range times {
			wg.Go(func() {
				err := ask(caller("ada"), size)
				if err != nil && !errors.Is(err, chat.ErrUploadQuota) {
					t.Error(err)
				}
				if err == nil {
					mu.Lock()
					n++
					mu.Unlock()
				}
			})
		}
		wg.Wait()
		return n
	}
	if n := given(1, 20); n != 5 {
		t.Fatalf("%d uploads, want 5", n)
	}
	other := caller("ada")
	other.App = "other"
	for _, who := range []chats.Caller{caller("bob"), other} {
		if err := ask(who, 100); err != nil {
			t.Fatal(err)
		}
	}
	clk.advance(24 * time.Hour)
	if n := given(100, 20); n != 2 {
		t.Fatalf("%d uploads of 100 bytes, want 2", n)
	}
	// Refusals count for nothing.
	if err := ask(caller("ada"), 50); err != nil {
		t.Fatal(err)
	}
	wantErr(t, "one byte more", ask(caller("ada"), 1), chat.ErrUploadQuota)
}

// TestLostUploads refuses to name files that nobody uploaded, and names them
// once they are there.
func TestLostUploads(t *testing.T) {
	lost := map[string]bool{"app/avatars/lost": true}
	fx := setup(t, func(o *chats.Options) { o.Storage = bucket{f: o.Storage.(bucket).f, lost: lost, stored: new(sync.Map)} })
	ctx := t.Context()
	alice := caller("alice")
	group, err := fx.svc.CreateGroup(ctx, alice, chats.GroupInput{Name: "g", MemberIDs: []string{"bob"}})
	if err != nil {
		t.Fatal(err)
	}
	id := group.Conversation.ID
	file, preview, picture := fmt.Sprintf("app/%d/lost", id), fmt.Sprintf("app/%d/preview", id), "app/avatars/lost"
	lost[file], lost[preview] = true, true
	send := func(a chat.Attachment) error {
		_, _, err := fx.svc.Send(ctx, alice, chats.SendInput{ConversationID: id, ClientMsgID: a.Key + a.ThumbnailKey, Kind: chat.Image, Content: chat.Content{Attachment: &a}})
		return err
	}
	name := func() map[string]error {
		_, update := fx.svc.UpdateGroup(ctx, alice, id, nil, &picture)
		_, create := fx.svc.CreateGroup(ctx, alice, chats.GroupInput{Name: "h", AvatarKey: picture})
		_, _, admin := fx.svc.AdminCreateGroup(ctx, chats.Admin{App: "app"}, "alice", chats.GroupInput{Name: "i", AvatarKey: picture}, nil)
		return map[string]error{
			"send": send(chat.Attachment{Key: file}), "send a preview": send(chat.Attachment{Key: fmt.Sprintf("app/%d/there", id), ThumbnailKey: preview}),
			"update a group": update, "create a group": create, "create a group as the backend": admin,
		}
	}
	for what, err := range name() {
		wantErr(t, what, err, chat.ErrInvalid)
	}
	clear(lost)
	for what, err := range name() {
		wantErr(t, what, err, nil)
	}
}

// TestStoresOnce copies a file once for all the messages that name it at the
// same time.
func TestStoresOnce(t *testing.T) {
	stored := new(sync.Map)
	fx := setup(t, func(o *chats.Options) {
		o.Storage = bucket{f: o.Storage.(bucket).f, stored: stored, slow: 300 * time.Millisecond}
	})
	ctx := t.Context()
	group, err := fx.svc.CreateGroup(ctx, caller("alice"), chats.GroupInput{Name: "g"})
	if err != nil {
		t.Fatal(err)
	}
	id := group.Conversation.ID
	key := fmt.Sprintf("app/%d/file", id)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			_, _, err := fx.svc.Send(ctx, caller("alice"), chats.SendInput{ConversationID: id, ClientMsgID: strconv.Itoa(i), Kind: chat.Image, Content: chat.Content{Attachment: &chat.Attachment{Key: key}}})
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n, ok := stored.Load(key); !ok || n.(*atomic.Int32).Load() != 1 {
		t.Fatal("stored other than once")
	}
}

func TestWithoutOptionalAdapters(t *testing.T) {
	fx := setup(t, func(o *chats.Options) {
		o.Storage, o.SendLimit, o.Typing, o.PushTargets = nil, nil, nil, nil
		rules(o).Filter, rules(o).HidePreviews, rules(o).ModeratorsRecall = nil, true, false
	})
	ctx := t.Context()
	_, err := fx.svc.CreateUpload(ctx, caller("a"), chats.UploadInput{Kind: chat.Image})
	wantErr(t, "uploads off", err, chat.ErrUploadsOff)
	_, _, err = fx.svc.DownloadURL(ctx, caller("a"), 1, "k")
	wantErr(t, "downloads off", err, chat.ErrUploadsOff)
	m, _, err := fx.svc.Send(ctx, caller("a"), chats.SendInput{PeerID: "b", Draft: text("1", "bad words pass")})
	if err != nil {
		t.Fatal(err)
	}
	if err := fx.svc.Typing(ctx, caller("a"), m.ConversationID, true); err != nil {
		t.Fatal(err)
	}
	fx.svc.SessionEnded(ctx, "app", "a")
	fx.svc.PushTokensChanged(ctx, "app", "a")
	if n := fx.events.notices[len(fx.events.notices)-1]; n.Preview != "" {
		t.Errorf("preview %q with previews hidden", n.Preview)
	}
	if _, err := chats.New(chats.Options{}); err == nil {
		t.Error("New without a store")
	}
}

func TestOwnerLeavesAndLastMemberDisbands(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()
	g, err := fx.svc.CreateGroup(ctx, caller("alice"), chats.GroupInput{Name: "Pair", MemberIDs: []string{"bob"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := fx.svc.Leave(ctx, caller("alice"), g.Conversation.ID); err != nil {
		t.Fatal(err)
	}
	v, err := fx.svc.Get(ctx, caller("bob"), g.Conversation.ID)
	if err != nil || v.Conversation.OwnerID != "bob" || v.Member.Role != chat.Owner {
		t.Fatalf("after the owner left: %+v, %v", v, err)
	}
	if err := fx.svc.Leave(ctx, caller("bob"), g.Conversation.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.svc.Get(ctx, caller("bob"), g.Conversation.ID); !errors.Is(err, chat.ErrNotFound) {
		t.Fatalf("the last member left: %v", err)
	}
}

func TestConcurrentSendsKeepOrder(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()
	g, err := fx.svc.CreateGroup(ctx, caller("u0"), chats.GroupInput{Name: "Busy", MemberIDs: []string{"u1", "u2", "u3"}})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for u := range 4 {
		wg.Go(func() {
			for i := range 10 {
				if _, _, err := fx.svc.Send(ctx, caller(fmt.Sprint("u", u)), chats.SendInput{ConversationID: g.Conversation.ID, Draft: text(fmt.Sprint(i), "x")}); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	// The events were staged in the order of their seqs.
	var last int64
	for _, m := range fx.events.messages {
		if m.Message.ConversationID != g.Conversation.ID {
			continue
		}
		if m.Message.Seq <= last {
			t.Fatalf("seq %d staged after %d", m.Message.Seq, last)
		}
		last = m.Message.Seq
	}
	if last != 41 {
		t.Fatalf("last seq %d", last)
	}
}

func TestRecallErasesHistoryAndDownloads(t *testing.T) {
	fx := setup(t, nil)
	s := fx.svc
	ctx := t.Context()
	a, b := caller("alice"), caller("bob")
	m, _, err := s.Send(ctx, a, chats.SendInput{PeerID: "bob", Draft: text("msg", "original")})
	if err != nil {
		t.Fatal(err)
	}
	id := m.ConversationID
	for _, v := range []string{"first edit", "final edit"} {
		if _, err = s.Edit(ctx, a, id, m.Seq, chats.EditInput{Text: v}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = s.Recall(ctx, a, id, m.Seq); err != nil {
		t.Fatal(err)
	}
	// Recreate a pre-upgrade edit whose recalled target lost its text.
	legacy, err := fx.store.Message(ctx, id, m.Seq+1)
	if err != nil {
		t.Fatal(err)
	}
	legacy.Content.Text = "legacy edit"
	if err := fx.store.UpdateMessage(ctx, legacy); err != nil {
		t.Fatal(err)
	}
	history, err := s.Pull(ctx, b, id, 0, 0, false)
	if err != nil || len(history.Messages) != 4 {
		t.Fatalf("history %v %v", history, err)
	}
	for _, event := range history.Messages {
		if event.Content.Text != "" {
			t.Errorf("seq %d retained text", event.Seq)
		}
	}
	key := fmt.Sprintf("app/%d/photo", id)
	image, _, err := s.Send(ctx, a, chats.SendInput{ConversationID: id, ClientMsgID: "photo", Kind: chat.Image, Content: chat.Content{Attachment: &chat.Attachment{Key: key, ContentType: "image/png", ThumbnailKey: key + "-thumb"}}})
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{key: "?type=image/png", key + "-thumb": ""} {
		if url, _, err := s.DownloadURL(ctx, b, id, k); err != nil || url != "https://bucket/"+k+want {
			t.Fatal(url, err)
		}
	}
	if _, err = s.Recall(ctx, a, id, image.Seq); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{key, key + "-thumb"} {
		if _, _, err := s.DownloadURL(ctx, b, id, k); !errors.Is(err, chat.ErrNotFound) {
			t.Errorf("recalled %q: %v", k, err)
		}
	}
}

func TestAnonymizeSameClientID(t *testing.T) {
	fx := setup(t, nil)
	s := fx.svc
	ctx := t.Context()
	group, err := s.CreateGroup(ctx, caller("owner"), chats.GroupInput{Name: "test", MemberIDs: []string{"bob", "carol"}})
	if err != nil {
		t.Fatal(err)
	}
	id := group.Conversation.ID
	for _, user := range []string{"bob", "carol"} {
		if _, _, err := s.Send(ctx, caller(user), chats.SendInput{ConversationID: id, Draft: text("same", "hi")}); err != nil {
			t.Fatal(err)
		}
	}
	badges, err := fx.store.(*persistence.Store).Badges(ctx, "app", []string{"owner", "bob", "carol"})
	if err != nil || badges["owner"] != 2 {
		t.Fatalf("badges %v %v", badges, err)
	}
	for _, user := range []string{"bob", "carol"} {
		if err := s.UserDeleted(ctx, "app", user, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	ms, err := fx.store.Messages(ctx, id, 1, 1, 100, false)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, m := range ms {
		if m.Kind == chat.Text {
			count++
			if m.SenderID != "" || m.ClientMsgID != "" {
				t.Fatal(m)
			}
		}
	}
	if count != 2 {
		t.Fatal(count)
	}
}
func TestMemberPageAfterLeave(t *testing.T) {
	s := setup(t, nil).svc
	ctx := t.Context()
	group, err := s.CreateGroup(ctx, caller("alice"), chats.GroupInput{Name: "test", MemberIDs: []string{"bob", "carol"}})
	if err != nil {
		t.Fatal(err)
	}
	id := group.Conversation.ID
	list, next, err := s.ListMembers(ctx, caller("carol"), id, 1, "")
	if err != nil || next == "" {
		t.Fatal(err)
	}
	if err := s.Leave(ctx, caller(list[0].UserID), id); err != nil {
		t.Fatal(err)
	}
	list, _, err = s.ListMembers(ctx, caller("carol"), id, 4, next)
	if err != nil || len(list) != 2 {
		t.Fatalf("after leave: %+v %v", list, err)
	}
}

// ward's events can be handled late and out of order, such as after an
// outage of the database.
func TestUserEventsOutOfOrder(t *testing.T) {
	fx := setup(t, nil)
	s, ctx := fx.svc, t.Context()
	start := time.Now().Add(-40 * 24 * time.Hour)
	want := func(name string) {
		t.Helper()
		if got, err := fx.store.UserName(ctx, "app", "bob"); err != nil || got != name {
			t.Fatalf("name %q %v, want %q", got, err, name)
		}
	}
	change := func(name string, after time.Duration) {
		t.Helper()
		if err := s.UserChanged(ctx, "app", "bob", name, start.Add(after)); err != nil {
			t.Fatal(err)
		}
	}
	change("Bobby", 2*time.Hour)
	change("Bob", time.Hour)
	want("Bobby")
	change("Rob", 3*time.Hour)
	want("Rob")
	if err := s.UserDeleted(ctx, "app", "bob", start.Add(5*time.Hour)); err != nil {
		t.Fatal(err)
	}
	change("Robert", 4*time.Hour)
	want("")
	change("Robert", 5*time.Hour) // the deletion wins a tie
	want("")
	// A user lark never heard of is marked too.
	if err := s.UserDeleted(ctx, "app", "new", time.Now()); err != nil {
		t.Fatal(err)
	}
	if n, err := fx.store.DeleteUserMarksBefore(ctx, time.Now().Add(-30*24*time.Hour)); err != nil || n != 1 {
		t.Fatalf("deleted %d marks, %v", n, err)
	}
}

func TestHousekeepBatches(t *testing.T) {
	db := openDB(t)
	if _, err := db.Exec(t.Context(), "INSERT INTO user_changes (app_id,user_id,seq,type,conversation_id,data,created_at) SELECT 'app','a',n,1,1,'{}',now()-interval '1 day' FROM generate_series(1,2001) n"); err != nil {
		t.Fatal(err)
	}
	n, err := persistence.New(db).DeleteChangesBefore(t.Context(), time.Now())
	if err != nil || n != 2001 {
		t.Fatalf("deleted %d %v", n, err)
	}
}

func TestMemberCannotDownloadEarlierAttachments(t *testing.T) {
	s := setup(t, nil).svc
	ctx := t.Context()
	owner := caller("owner")
	group, err := s.CreateGroup(ctx, owner, chats.GroupInput{Name: "team", MemberIDs: []string{"bob", "carol"}})
	if err != nil {
		t.Fatal(err)
	}
	id := group.Conversation.ID
	key := fmt.Sprintf("app/%d/early", id)
	_, _, err = s.Send(ctx, owner, chats.SendInput{ConversationID: id, ClientMsgID: "early", Kind: chat.Image, Content: chat.Content{Attachment: &chat.Attachment{Key: key, ThumbnailKey: key + "-thumb"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddMembers(ctx, owner, id, []string{"late"}); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{key, key + "-thumb"} {
		if _, _, err := s.DownloadURL(ctx, caller("late"), id, k); !errors.Is(err, chat.ErrNotFound) {
			t.Fatal(k, err)
		}
		if _, _, err := s.DownloadURL(ctx, caller("bob"), id, k); err != nil {
			t.Fatal(k, err)
		}
	}
}

type retryTargets struct{ attempts int }

func (r *retryTargets) Forget(context.Context, string, string) error {
	r.attempts++
	if r.attempts == 1 {
		return errors.New("publish failed")
	}
	return nil
}
func TestUserDeletedAfterPublishFailure(t *testing.T) {
	targets := new(retryTargets)
	fx := setup(t, func(o *chats.Options) { o.PushTargets = targets })
	s, ctx := fx.svc, t.Context()
	msg, _, err := s.Send(ctx, caller("alice"), chats.SendInput{PeerID: "bob", Draft: text("before", "hello")})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UserDeleted(ctx, "app", "alice", time.Now()); err == nil {
		t.Fatal("lost publish failure")
	}
	if err := s.UserDeleted(ctx, "app", "alice", time.Now()); err != nil || targets.attempts != 2 {
		t.Fatal(err, targets.attempts)
	}
	got, err := fx.store.Message(ctx, msg.ConversationID, msg.Seq)
	if err != nil || got.SenderID != "" || got.ClientMsgID != "" {
		t.Fatal(got, err)
	}
}

func TestMentionsAndReplies(t *testing.T) {
	fx := setup(t, func(o *chats.Options) { rules(o).Limits.MaxMentions = new(3) })
	ctx := t.Context()
	alice, bob, dave := caller("alice"), caller("bob"), caller("dave")
	g, err := fx.svc.CreateGroup(ctx, alice, chats.GroupInput{Name: "Team", MemberIDs: []string{"bob", "carol"}})
	if err != nil {
		t.Fatal(err)
	}
	id := g.Conversation.ID
	send := func(who chats.Caller, d chat.Draft) (chat.Message, error) {
		m, _, err := fx.svc.Send(ctx, who, chats.SendInput{ConversationID: id, Draft: d})
		return m, err
	}
	mention := func(clientID string, ids []string, all bool) chat.Draft {
		d := text(clientID, "hey")
		d.Content.Mentions, d.Content.MentionAll = ids, all
		return d
	}

	// Mentions are deduplicated and need not be members.
	first, err := send(alice, mention("m1", []string{"bob", "agent:helper", "bob"}, false))
	if err != nil || !slices.Equal(first.Content.Mentions, []string{"bob", "agent:helper"}) {
		t.Fatalf("send %+v: %v", first.Content, err)
	}
	if n := fx.events.notices[len(fx.events.notices)-1]; !slices.Equal(n.Mentions, first.Content.Mentions) || n.MentionAll || !n.Mentioned("bob") {
		t.Errorf("notice %+v", n)
	}
	_, err = send(alice, mention("m2", []string{"a b"}, false))
	wantErr(t, "bad mention", err, chat.ErrInvalid)
	_, err = send(alice, mention("m2", []string{"a", "b", "c", "d"}, false))
	wantErr(t, "too many mentions", err, chat.ErrInvalid)

	// Everyone: the owner and admins, in groups.
	_, err = send(bob, mention("b1", nil, true))
	wantErr(t, "a member mentions everyone", err, chat.ErrForbidden)
	all, err := send(alice, mention("m3", nil, true))
	if err != nil || !all.Content.MentionAll || !fx.events.notices[len(fx.events.notices)-1].MentionAll {
		t.Fatalf("everyone: %+v, %v", all, err)
	}
	direct, err := fx.svc.CreateDirect(ctx, alice, "bob")
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = fx.svc.Send(ctx, alice, chats.SendInput{ConversationID: direct.Conversation.ID, Draft: mention("d1", nil, true)})
	wantErr(t, "everyone in a direct conversation", err, chat.ErrNotGroup)

	// An attachment's caption mentions too.
	img := chat.Draft{ClientMsgID: "i1", Kind: chat.Image, Content: chat.Content{
		Attachment: &chat.Attachment{Key: fmt.Sprintf("app/%d/k", id), Caption: "@Bob"}, Mentions: []string{"bob"},
	}}
	if m, err := send(alice, img); err != nil || !slices.Equal(m.Content.Mentions, []string{"bob"}) {
		t.Fatalf("image: %+v, %v", m, err)
	}

	// Replies answer a message that a member sent, which the replier can
	// read and that is still there.
	var reply chat.Message
	fx.faults(t, "Send a reply", func() (err error) {
		d := text("b2", "sure")
		d.ReplyToSeq = first.Seq
		reply, err = send(bob, d)
		return err
	})
	if reply.ReplyToSeq != first.Seq {
		t.Fatalf("reply %+v", reply)
	}
	replyTo := func(who chats.Caller, clientID string, seq int64) error {
		d := text(clientID, "re")
		d.ReplyToSeq = seq
		_, err := send(who, d)
		return err
	}
	wantErr(t, "reply to a system message", replyTo(bob, "b3", 1), chat.ErrInvalid)
	wantErr(t, "reply to the future", replyTo(bob, "b3", 1000), chat.ErrMessageNotFound)
	wantErr(t, "negative reply", replyTo(bob, "b3", -1), chat.ErrInvalid)
	if _, err := fx.svc.Recall(ctx, alice, id, all.Seq); err != nil {
		t.Fatal(err)
	}
	wantErr(t, "reply to a recalled message", replyTo(bob, "b3", all.Seq), chat.ErrInvalid)
	if _, err := fx.svc.AddMembers(ctx, alice, id, []string{"dave"}); err != nil {
		t.Fatal(err)
	}
	wantErr(t, "reply from before joining", replyTo(dave, "d1", first.Seq), chat.ErrMessageNotFound)

	// An edit replaces the mentions; a recall erases them.
	edit, err := fx.svc.Edit(ctx, alice, id, first.Seq, chats.EditInput{Text: "hey @Carol", Mentions: []string{"carol", "carol"}})
	if err != nil || !slices.Equal(edit.Content.Mentions, []string{"carol"}) || edit.Content.Text != "hey @Carol" {
		t.Fatalf("edit %+v: %v", edit, err)
	}
	_, err = fx.svc.Edit(ctx, alice, id, first.Seq, chats.EditInput{Text: "x", Mentions: []string{""}})
	wantErr(t, "edit to a bad mention", err, chat.ErrInvalid)
	_, err = fx.svc.Edit(ctx, bob, id, reply.Seq, chats.EditInput{Text: "all of you", MentionAll: true})
	wantErr(t, "a member edits in everyone", err, chat.ErrForbidden)
	pulled, err := fx.svc.Pull(ctx, bob, id, 0, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	bySeq := map[int64]chat.Message{}
	for _, m := range pulled.Messages {
		bySeq[m.Seq] = m
	}
	if m := bySeq[first.Seq]; !slices.Equal(m.Content.Mentions, []string{"carol"}) || m.EditedAt.IsZero() {
		t.Errorf("edited %+v", m)
	}
	if m := bySeq[reply.Seq]; m.ReplyToSeq != first.Seq {
		t.Errorf("pulled reply %+v", m)
	}
	if m := bySeq[all.Seq]; !m.Recalled || m.Content.MentionAll {
		t.Errorf("recalled %+v", m)
	}
	if _, err := fx.svc.Edit(ctx, alice, id, first.Seq, chats.EditInput{Text: "nobody"}); err != nil {
		t.Fatal(err)
	}
	if m, err := fx.store.Message(ctx, id, first.Seq); err != nil || m.Content.Mentions != nil || m.Content.MentionAll {
		t.Errorf("edited without mentions %+v: %v", m.Content, err)
	}
}
