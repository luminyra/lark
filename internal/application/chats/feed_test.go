//go:build integration

package chats_test

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/dove"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/lark/event"
	"github.com/luminyra/lark/internal/adapter/feed"
	"github.com/luminyra/lark/internal/adapter/persistence"
	"github.com/luminyra/lark/internal/adapter/persistence/dbtest"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/writ"
	"github.com/luminyra/writ/writsql"
)

// faultyMapper fails the mapping that its injector picks, which fails the
// staging of the events and the command's transaction with it.
func faultyMapper(m feed.Mapper, f *injector) writsql.Mapper {
	return func(e writ.Event) ([]dove.Message, error) {
		if err := f.fail(); err != nil {
			return nil, err
		}
		return m.Map(e)
	}
}

// published collects what a relay publishes.
type published struct {
	mu   sync.Mutex
	msgs []dove.Message
}

func (p *published) Publish(_ context.Context, msgs ...dove.Message) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.msgs = append(p.msgs, msgs...)
	return nil
}

func (p *published) snapshot() []dove.Message {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.msgs)
}

// feedFixture is a fixture whose commands stage their events in a real
// events outbox with writsql.Commit, in the transactions of a real store.
type feedFixture struct {
	*fixture
	box *outbox.Outbox
}

func setupFeed(t *testing.T, content bool) *feedFixture {
	t.Helper()
	db := dbtest.DB(t)
	box, err := outbox.New(db.Pool(), outbox.Config{Table: "lark_events", Dialect: outbox.Postgres})
	if err != nil {
		t.Fatal(err)
	}
	f := &injector{}
	ev := &events{f: f}
	store := persistence.New(db)
	svc, err := chats.New(chats.Options{
		Store: faultyStore{next: store, f: f}, IDs: &ids{f: f}, Events: ev, Typing: ev, PushTargets: ev,
		Commit: writsql.Commit(db, box, faultyMapper(feed.Mapper{Content: content}, f)),
		Groups: chat.GroupRules{MaxMembers: 10}, ModeratorsRecall: true, RecallWindow: time.Hour, EditWindow: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	return &feedFixture{fixture: &fixture{svc: svc, store: store, f: f, events: ev}, box: box}
}

// relay publishes what the outbox holds and returns it once there are n.
func (fx *feedFixture) relay(t *testing.T, n int) []dove.Message {
	t.Helper()
	pub := &published{}
	r := fx.box.Relay(pub, outbox.RelayConfig{Interval: 10 * time.Millisecond, Concurrency: 4})
	if err := r.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for len(pub.snapshot()) < n && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	// A little longer, for any event that should not be there.
	time.Sleep(100 * time.Millisecond)
	if err := r.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	return pub.snapshot()
}

// TestFeedCommitsWithTheChange fails every use case at each of its calls in
// turn, the staging of the event included: an event is staged exactly when
// its transaction commits, and a failure that rolls back leaves none.
func TestFeedCommitsWithTheChange(t *testing.T) {
	fx := setupFeed(t, true)
	ctx := t.Context()
	alice, bob, carol := caller("alice"), caller("bob"), caller("carol")

	var direct chat.View
	fx.faults(t, "CreateDirect", func() (err error) {
		direct, err = fx.svc.CreateDirect(ctx, alice, "bob")
		return err
	})
	var sent chat.Message
	fx.faults(t, "Send", func() (err error) {
		d := text("m1", "hello @helper")
		d.Content.Mentions = []string{"agent:helper"}
		sent, _, err = fx.svc.Send(ctx, alice, chats.SendInput{ConversationID: direct.Conversation.ID, Draft: d})
		return err
	})
	fx.faults(t, "Edit", func() error {
		_, err := fx.svc.Edit(ctx, alice, direct.Conversation.ID, sent.Seq, chats.EditInput{Text: "hello @helper, please", Mentions: []string{"agent:helper", "bob"}})
		return err
	})
	fx.faults(t, "Recall", func() error {
		_, err := fx.svc.Recall(ctx, alice, direct.Conversation.ID, sent.Seq)
		return err
	})
	fx.faults(t, "MarkRead", func() error {
		_, _, err := fx.svc.MarkRead(ctx, bob, direct.Conversation.ID, 0)
		return err
	})

	var group chat.View
	fx.faults(t, "CreateGroup", func() (err error) {
		group, err = fx.svc.CreateGroup(ctx, alice, chats.GroupInput{Name: "Team", MemberIDs: []string{"bob"}})
		return err
	})
	id := group.Conversation.ID
	fx.faults(t, "AddMembers", func() error { _, err := fx.svc.AddMembers(ctx, alice, id, []string{"carol", "dave"}); return err })
	name := "Crew"
	fx.faults(t, "UpdateGroup", func() error { _, err := fx.svc.UpdateGroup(ctx, alice, id, &name, nil); return err })
	fx.faults(t, "SetRole", func() error { return fx.svc.SetRole(ctx, alice, id, "bob", chat.Admin) })
	fx.faults(t, "RemoveMember", func() error { return fx.svc.RemoveMember(ctx, bob, id, "dave") })
	fx.faults(t, "Transfer", func() error { return fx.svc.Transfer(ctx, alice, id, "carol") })
	fx.faults(t, "Leave", func() error { return fx.svc.Leave(ctx, alice, id) })
	fx.faults(t, "Send in a group", func() error {
		_, _, err := fx.svc.Send(ctx, carol, chats.SendInput{ConversationID: id, Draft: text("c1", "bye")})
		return err
	})
	fx.faults(t, "Disband", func() error { return fx.svc.Disband(ctx, carol, id) })

	want := []struct {
		conversation int64
		t            event.Type
	}{
		{direct.Conversation.ID, event.ConversationCreated},
		{direct.Conversation.ID, event.MessageCreated},
		{direct.Conversation.ID, event.MessageEdited},
		{direct.Conversation.ID, event.MessageRecalled},
		{id, event.ConversationCreated},
		{id, event.MembersAdded},
		{id, event.ConversationUpdated},
		{id, event.MembersRoleChanged},
		{id, event.MembersRemoved},
		{id, event.MembersRoleChanged},
		{id, event.MembersRemoved},
		{id, event.MessageCreated},
		{id, event.ConversationDisbanded},
	}
	got := fx.relay(t, len(want))
	if len(got) != len(want) {
		t.Fatalf("published %d events, want %d", len(got), len(want))
	}
	// Each conversation's events arrive in the order they committed.
	byConversation := map[string][]event.Type{}
	ids := map[string]bool{}
	for _, m := range got {
		byConversation[m.Key] = append(byConversation[m.Key], event.Type(m.Headers[event.HeaderType]))
		if m.ID == "" || ids[m.ID] {
			t.Errorf("event ID %q missing or repeated", m.ID)
		}
		// writsql.Commit names the domain event and its conversation; the
		// relay of the events leaves these headers out.
		if m.Headers[writsql.HeaderEvent] == "" || "c:"+m.Headers[writsql.HeaderAggregate] != m.Key {
			t.Errorf("event %s: writ headers %v", m.ID, m.Headers)
		}
		ids[m.ID] = true
	}
	wanted := map[string][]event.Type{}
	for _, w := range want {
		key := fmt.Sprint("c:", w.conversation)
		wanted[key] = append(wanted[key], w.t)
	}
	for key, types := range wanted {
		if !slices.Equal(byConversation[key], types) {
			t.Errorf("%s published\n %v\nwant\n %v", key, byConversation[key], types)
		}
	}
	for _, m := range got {
		switch m.Headers[event.HeaderType] {
		case string(event.MessageEdited):
			edit, err := event.Decode[event.MessageChangeData](m.ID, m.Payload)
			if err != nil || edit.Data.Content == nil || edit.Data.Content.Text != "hello @helper, please" || edit.Data.TargetSeq != sent.Seq ||
				!slices.Equal(edit.Data.Mentions, []string{"agent:helper", "bob"}) {
				t.Errorf("edit %+v: %v", edit, err)
			}
		case string(event.MessageCreated):
			created, err := event.Decode[event.MessageData](m.ID, m.Payload)
			if err != nil || created.Data.ConversationID == direct.Conversation.ID && !created.Data.Mentioned("agent:helper") {
				t.Errorf("created %+v: %v", created, err)
			}
		}
	}
}

// TestFeedKeepsConversationOrder sends to one group from several users at
// once: the relay publishes its message.created events in seq order, with
// no seq missing.
func TestFeedKeepsConversationOrder(t *testing.T) {
	fx := setupFeed(t, false)
	ctx := t.Context()
	g, err := fx.svc.CreateGroup(ctx, caller("u0"), chats.GroupInput{Name: "Busy", MemberIDs: []string{"u1", "u2", "u3"}})
	if err != nil {
		t.Fatal(err)
	}
	other, err := fx.svc.CreateGroup(ctx, caller("u0"), chats.GroupInput{Name: "Quiet", MemberIDs: []string{"u1"}})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for u := range 4 {
		wg.Go(func() {
			for i := range 10 {
				for _, c := range []int64{g.Conversation.ID, other.Conversation.ID} {
					if u > 1 && c == other.Conversation.ID {
						continue
					}
					if _, _, err := fx.svc.Send(ctx, caller(fmt.Sprint("u", u)), chats.SendInput{ConversationID: c, Draft: text(fmt.Sprint(i), "secret")}); err != nil {
						t.Error(err)
					}
				}
			}
		})
	}
	wg.Wait()
	got := fx.relay(t, 2+40+20)
	// Seq 1 is each group's System message of its creation.
	last := map[int64]int64{g.Conversation.ID: 1, other.Conversation.ID: 1}
	for _, m := range got {
		if m.Headers[event.HeaderType] != string(event.MessageCreated) {
			continue
		}
		msg, err := event.Decode[event.MessageData](m.ID, m.Payload)
		if err != nil {
			t.Fatal(err)
		}
		d := msg.Data
		if d.Seq != last[d.ConversationID]+1 {
			t.Fatalf("conversation %d: seq %d published after %d", d.ConversationID, d.Seq, last[d.ConversationID])
		}
		last[d.ConversationID] = d.Seq
		if d.Content != nil {
			t.Fatalf("content published with include_content off: %+v", d.Content)
		}
	}
	if last[g.Conversation.ID] != 41 || last[other.Conversation.ID] != 21 {
		t.Fatalf("last seqs %v", last)
	}
}
