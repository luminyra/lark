//go:build integration

package chats_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
)

const (
	thumb = "👍"
	heart = "❤️"
	laugh = "😂"
)

func reacting(t *testing.T, change func(*chats.Options)) searchFixture {
	return searching(t, func(o *chats.Options) {
		rules(o).Reactions = chats.ReactionRules{Enabled: true, MaxPerUser: 2, MaxEmojis: 3}
		if change != nil {
			change(o)
		}
	})
}

// on formats reactions, "+" after those of the reader.
func on(list []chat.ReactionCount) string {
	s := ""
	for _, r := range list {
		s += r.Emoji + strconv.Itoa(r.Count)
		if r.Mine {
			s += "+"
		}
	}
	return s
}

// reactions returns the reactions to the message at seq as c pulls them.
func (fx searchFixture) reactions(t *testing.T, c chats.Caller, id, seq int64) string {
	t.Helper()
	r, err := fx.svc.Pull(t.Context(), c, id, seq, 1, false)
	if err != nil || len(r.Messages) != 1 {
		t.Fatalf("pull %d: %+v, %v", seq, r, err)
	}
	return on(r.Messages[0].Reactions)
}

func TestReactions(t *testing.T) {
	fx := reacting(t, nil)
	ctx := t.Context()
	alice, bob, carol := caller("alice"), caller("bob"), caller("carol")
	id := team(t, fx.fixture)
	m := fx.send(t, alice, id, "1", "tea")

	got, err := fx.svc.AddReaction(ctx, bob, id, m.Seq, thumb)
	if err != nil || got.Event == nil || on(got.Reactions) != "👍1+" {
		t.Fatalf("add: %+v, %v", got, err)
	}
	e := *got.Event
	if e.Seq != m.Seq+1 || e.Kind != chat.React || e.TargetSeq != m.Seq || e.SenderID != "bob" || *e.Content.Reaction != (chat.ReactionChange{Emoji: thumb, Count: 1}) {
		t.Fatalf("event %+v", e)
	}
	staged := fx.events.messages[len(fx.events.messages)-1]
	if staged.Message.Seq != e.Seq || staged.Session != "s-bob" || staged.Notify != nil {
		t.Fatalf("staged %+v", staged)
	}
	// Again, in another form, changes nothing and posts nothing.
	got, err = fx.svc.AddReaction(ctx, bob, id, m.Seq, thumb+"\uFE0F")
	if err != nil || got.Event != nil || on(got.Reactions) != "👍1+" {
		t.Fatalf("add again: %+v, %v", got, err)
	}
	if got, err = fx.svc.AddReaction(ctx, alice, id, m.Seq, "❤"); err != nil || on(got.Reactions) != "👍1❤️1+" || got.Event.Content.Reaction.Emoji != heart {
		t.Fatalf("another emoji: %+v, %v", got, err)
	}
	if got, err = fx.svc.AddReaction(ctx, alice, id, m.Seq, thumb); err != nil || on(got.Reactions) != "👍2+❤️1+" || got.Event.Content.Reaction.Count != 2 {
		t.Fatalf("a second member: %+v, %v", got, err)
	}
	if s := fx.reactions(t, bob, id, m.Seq); s != "👍2+❤️1" {
		t.Errorf("bob pulls %s", s)
	}
	if s := fx.reactions(t, carol, id, m.Seq); s != "👍2❤️1" {
		t.Errorf("carol pulls %s", s)
	}
	found, _, err := fx.svc.Search(ctx, bob, words("tea"))
	if err != nil || on(found[0].Message.Reactions) != "👍2+❤️1" {
		t.Errorf("bob finds %+v, %v", found, err)
	}
	// Reactions count as unread for nobody.
	if v, err := fx.svc.Get(ctx, carol, id); err != nil || v.Member.Unread(v.Conversation) != 1 {
		t.Errorf("carol's unread %+v, %v", v, err)
	}

	got, err = fx.svc.RemoveReaction(ctx, bob, id, m.Seq, thumb)
	if err != nil || on(got.Reactions) != "❤️1👍1" || *got.Event.Content.Reaction != (chat.ReactionChange{Emoji: thumb, Removed: true, Count: 1}) {
		t.Fatalf("remove: %+v, %v", got, err)
	}
	if got, err = fx.svc.RemoveReaction(ctx, bob, id, m.Seq, thumb); err != nil || got.Event != nil || on(got.Reactions) != "❤️1👍1" {
		t.Fatalf("remove again: %+v, %v", got, err)
	}
	// The last one takes the emoji with it.
	if got, err = fx.svc.RemoveReaction(ctx, alice, id, m.Seq, heart); err != nil || on(got.Reactions) != "👍1+" || got.Event.Content.Reaction.Count != 0 {
		t.Fatalf("remove the last: %+v, %v", got, err)
	}

	// Applying the events in order gives the counts that a read does.
	pulled, err := fx.svc.Pull(ctx, carol, id, m.Seq+1, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, m := range pulled.Messages {
		if r := m.Content.Reaction; r != nil {
			counts[r.Emoji] = r.Count
		}
	}
	if counts[thumb] != 1 || counts[heart] != 0 {
		t.Errorf("replayed %v", counts)
	}
}

func TestReactionRefusals(t *testing.T) {
	fx := reacting(t, nil)
	ctx := t.Context()
	alice, bob, carol := caller("alice"), caller("bob"), caller("carol")
	id := team(t, fx.fixture)
	m := fx.send(t, alice, id, "1", "one")
	add := func(what string, c chats.Caller, id, seq int64, emoji string, want error) {
		t.Helper()
		_, err := fx.svc.AddReaction(ctx, c, id, seq, emoji)
		if want == nil && err == nil {
			return
		}
		wantErr(t, what, err, want)
	}
	add("no emoji", bob, id, m.Seq, "", chat.ErrInvalid)
	add("a word", bob, id, m.Seq, "yes", chat.ErrInvalid)
	add("no seq", bob, id, 0, thumb, chat.ErrInvalid)
	add("no conversation", bob, 0, 1, thumb, chat.ErrInvalid)
	add("a system message", bob, id, 1, thumb, chat.ErrNotReactable)
	add("no such message", bob, id, 99, thumb, chat.ErrMessageNotFound)
	add("a stranger", caller("zed"), id, m.Seq, thumb, chat.ErrNotMember)
	add("another app", chats.Caller{App: "other", User: "bob"}, id, m.Seq, thumb, chat.ErrNotFound)

	// Two emoji for each member, three for the message.
	add("first", bob, id, m.Seq, thumb, nil)
	add("second", bob, id, m.Seq, heart, nil)
	add("third of one member", bob, id, m.Seq, laugh, chat.ErrTooManyReactions)
	add("third", carol, id, m.Seq, laugh, nil)
	add("fourth", carol, id, m.Seq, "🎉", chat.ErrTooManyReactions)
	add("one that is there", carol, id, m.Seq, thumb, nil)
	add("a retry at the limit", carol, id, m.Seq, thumb, nil)
	if s := fx.reactions(t, bob, id, m.Seq); s != "👍2+❤️1+😂1" {
		t.Errorf("reactions %s", s)
	}

	// A reaction to a reaction is none.
	add("a reaction", alice, id, m.Seq+1, thumb, chat.ErrNotReactable)
	_, err := fx.svc.Recall(ctx, alice, id, m.Seq+1)
	wantErr(t, "recall a reaction", err, chat.ErrNotRecallable)
	reply := text("r", "re")
	reply.ReplyToSeq = m.Seq + 1
	_, _, err = fx.svc.Send(ctx, alice, chats.SendInput{ConversationID: id, Draft: reply})
	wantErr(t, "reply to a reaction", err, chat.ErrInvalid)

	// A silenced group reacts no more, but takes back what it has.
	if _, err := fx.svc.SetGroupSilence(ctx, alice, id, true); err != nil {
		t.Fatal(err)
	}
	other := fx.send(t, alice, id, "2", "two")
	add("silenced", carol, id, other.Seq, thumb, chat.ErrGroupSilenced)
	add("a retry while silenced", carol, id, m.Seq, thumb, nil)
	if got, err := fx.svc.RemoveReaction(ctx, carol, id, m.Seq, thumb); err != nil || got.Event == nil {
		t.Errorf("take back while silenced: %+v, %v", got, err)
	}
	fx.limit.allow = false
	add("over the rate", alice, id, other.Seq, thumb, chat.ErrRateLimited)
	_, err = fx.svc.RemoveReaction(ctx, bob, id, m.Seq, heart)
	wantErr(t, "remove over the rate", err, chat.ErrRateLimited)
	fx.limit.allow = true

	// Off, nothing works, and reads carry no reactions.
	off := reacting(t, func(o *chats.Options) { rules(o).Reactions.Enabled = false; o.Store = fx.store })
	_, err = off.svc.AddReaction(ctx, bob, id, m.Seq, thumb)
	wantErr(t, "add when off", err, chat.ErrReactionsOff)
	_, err = off.svc.RemoveReaction(ctx, bob, id, m.Seq, heart)
	wantErr(t, "remove when off", err, chat.ErrReactionsOff)
	_, _, err = off.svc.ListReactions(ctx, bob, id, m.Seq, "", 0, "")
	wantErr(t, "list when off", err, chat.ErrReactionsOff)
	if s := off.reactions(t, bob, id, m.Seq); s != "" {
		t.Errorf("read when off: %s", s)
	}
}

func TestReactionsKeepToFloors(t *testing.T) {
	fx := reacting(t, nil)
	ctx := t.Context()
	alice, bob, erin := caller("alice"), caller("bob"), caller("erin")
	id := team(t, fx.fixture)
	m := fx.send(t, alice, id, "1", "one")
	if _, err := fx.svc.AddReaction(ctx, bob, id, m.Seq, thumb); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.svc.AddMembers(ctx, alice, id, []string{"erin"}); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.svc.ClearHistory(ctx, bob, id, m.Seq); err != nil {
		t.Fatal(err)
	}
	for _, c := range []chats.Caller{bob, erin} {
		_, err := fx.svc.AddReaction(ctx, c, id, m.Seq, heart)
		wantErr(t, c.User+" adds", err, chat.ErrMessageNotFound)
		_, err = fx.svc.RemoveReaction(ctx, c, id, m.Seq, thumb)
		wantErr(t, c.User+" removes", err, chat.ErrMessageNotFound)
		_, _, err = fx.svc.ListReactions(ctx, c, id, m.Seq, "", 0, "")
		wantErr(t, c.User+" lists", err, chat.ErrMessageNotFound)
	}
	got, err := fx.svc.AddReaction(ctx, alice, id, m.Seq, heart)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []chats.Caller{bob, erin} {
		r, err := fx.svc.Pull(ctx, c, id, got.Event.Seq, 1, false)
		if err != nil || len(r.Messages) != 1 || r.Messages[0].TargetSeq != m.Seq || r.Messages[0].Content.Reaction != nil {
			t.Errorf("%s pulls %+v, %v", c.User, r, err)
		}
	}
	// A hidden conversation stays hidden, and syncs all the same.
	carol := caller("carol")
	cursor, err := fx.svc.Sync(ctx, carol, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := fx.svc.Hide(ctx, carol, id); err != nil {
		t.Fatal(err)
	}
	if got, err = fx.svc.AddReaction(ctx, alice, id, m.Seq, laugh); err != nil {
		t.Fatal(err)
	}
	if v, err := fx.svc.Get(ctx, carol, id); err != nil || !v.Member.Hidden {
		t.Errorf("hidden %+v, %v", v.Member, err)
	}
	synced, err := fx.svc.Sync(ctx, carol, cursor.Cursor, 0)
	if err != nil || !slices.ContainsFunc(synced.Conversations, func(c chat.Conversation) bool { return c.ID == id && c.MaxSeq == got.Event.Seq }) {
		t.Errorf("synced %+v, %v", synced.Conversations, err)
	}
}

func TestRecallAndAnonymizeReactions(t *testing.T) {
	fx := reacting(t, nil)
	ctx := t.Context()
	alice, bob, carol := caller("alice"), caller("bob"), caller("carol")
	id := team(t, fx.fixture)
	first, second := fx.send(t, alice, id, "1", "one"), fx.send(t, alice, id, "2", "two")
	react := func(c chats.Caller, seq int64, emoji string) {
		t.Helper()
		if _, err := fx.svc.AddReaction(ctx, c, id, seq, emoji); err != nil {
			t.Fatal(err)
		}
	}
	react(bob, first.Seq, thumb)
	react(bob, second.Seq, thumb)
	react(carol, second.Seq, thumb)
	react(bob, second.Seq, heart)

	if _, err := fx.svc.Recall(ctx, alice, id, first.Seq); err != nil {
		t.Fatal(err)
	}
	if s := fx.reactions(t, bob, id, first.Seq); s != "" {
		t.Errorf("a recalled message keeps %s", s)
	}
	if list, next, err := fx.svc.ListReactions(ctx, bob, id, first.Seq, "", 0, ""); err != nil || len(list) != 0 || next != "" {
		t.Errorf("reactions to it: %+v, %v", list, err)
	}
	_, err := fx.svc.AddReaction(ctx, bob, id, first.Seq, thumb)
	wantErr(t, "react to it", err, chat.ErrNotReactable)
	if got, err := fx.svc.RemoveReaction(ctx, bob, id, first.Seq, thumb); err != nil || got.Event != nil {
		t.Errorf("take back from it: %+v, %v", got, err)
	}
	r, err := fx.svc.Pull(ctx, bob, id, 0, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, m := range r.Messages {
		if m.Kind == chat.React {
			n++
			if erased := m.Content.Reaction == nil; erased != (m.TargetSeq == first.Seq) {
				t.Errorf("event %+v", m)
			}
		}
	}
	if n != 4 {
		t.Errorf("%d events", n)
	}
	rows, err := fx.db.Get[int](ctx, "SELECT count(*) FROM reactions WHERE seq = @seq", cask.Args{"seq": first.Seq})
	if err != nil || rows != 0 {
		t.Errorf("%d rows stay, %v", rows, err)
	}

	// A deleted user's reactions count on, without the user.
	if err := fx.svc.UserDeleted(ctx, "app", "bob", time.Now()); err != nil {
		t.Fatal(err)
	}
	if s := fx.reactions(t, carol, id, second.Seq); s != "👍2+❤️1" {
		t.Errorf("after the user is deleted: %s", s)
	}
	list, _, err := fx.svc.ListReactions(ctx, carol, id, second.Seq, thumb, 0, "")
	if err != nil || len(list) != 2 || list[0].UserID != "" || list[1].UserID != "carol" {
		t.Errorf("who reacted: %+v, %v", list, err)
	}
	if err := fx.svc.UserDeleted(ctx, "app", "carol", time.Now()); err != nil {
		t.Fatal(err)
	}
	if s := fx.reactions(t, alice, id, second.Seq); s != "👍2❤️1" {
		t.Errorf("after two: %s", s)
	}
	// Disbanding deletes them.
	if err := fx.svc.Disband(ctx, alice, id); err != nil {
		t.Fatal(err)
	}
	if rows, err := fx.db.Get[int](ctx, "SELECT count(*) FROM reactions"); err != nil || rows != 0 {
		t.Errorf("%d rows after disbanding, %v", rows, err)
	}
}

func TestListReactions(t *testing.T) {
	fx := reacting(t, func(o *chats.Options) { rules(o).Reactions.MaxPerUser = 5 })
	ctx := t.Context()
	alice, bob, carol := caller("alice"), caller("bob"), caller("carol")
	id := team(t, fx.fixture)
	m := fx.send(t, alice, id, "1", "one")
	var want []string
	for _, emoji := range []string{thumb, heart} {
		for _, c := range []chats.Caller{carol, alice, bob} {
			if _, err := fx.svc.AddReaction(ctx, c, id, m.Seq, emoji); err != nil {
				t.Fatal(err)
			}
			want = append(want, c.User+emoji)
		}
	}
	for _, size := range []int{1, 2, 3, 6, 100} {
		var got []string
		token := ""
		for {
			list, next, err := fx.svc.ListReactions(ctx, bob, id, m.Seq, "", size, token)
			if err != nil || len(list) == 0 || len(list) > size {
				t.Fatalf("pages of %d: %+v, %v", size, list, err)
			}
			for _, r := range list {
				got = append(got, r.UserID+r.Emoji)
				if r.At.IsZero() {
					t.Errorf("no time: %+v", r)
				}
			}
			if next == "" {
				break
			}
			token = next
		}
		if !slices.Equal(got, want) {
			t.Errorf("pages of %d: %v", size, got)
		}
	}
	if list, _, err := fx.svc.ListReactions(ctx, bob, id, m.Seq, "❤", 0, ""); err != nil || len(list) != 3 {
		t.Errorf("one emoji: %+v, %v", list, err)
	}
	for what, call := range map[string]func() error{
		"size":  func() error { _, _, err := fx.svc.ListReactions(ctx, bob, id, m.Seq, "", -1, ""); return err },
		"emoji": func() error { _, _, err := fx.svc.ListReactions(ctx, bob, id, m.Seq, "x", 0, ""); return err },
		"token": func() error { _, _, err := fx.svc.ListReactions(ctx, bob, id, m.Seq, "", 0, "%"); return err },
		"empty": func() error { _, _, err := fx.svc.ListReactions(ctx, bob, id, m.Seq, "", 0, "e30"); return err },
		"seq":   func() error { _, _, err := fx.svc.ListReactions(ctx, bob, id, 0, "", 0, ""); return err },
	} {
		wantErr(t, what, call(), chat.ErrInvalid)
	}
	_, _, err := fx.svc.ListReactions(ctx, bob, id, 99, "", 0, "")
	wantErr(t, "no such message", err, chat.ErrMessageNotFound)
	_, _, err = fx.svc.ListReactions(ctx, caller("zed"), id, m.Seq, "", 0, "")
	wantErr(t, "a stranger", err, chat.ErrNotMember)
}

// TestConcurrentReactions has members toggle emoji at once, with retries:
// the last event of each emoji has the count that reads give, and the
// numbers have no gaps.
func TestConcurrentReactions(t *testing.T) {
	fx := reacting(t, func(o *chats.Options) {
		rules(o).Groups.MaxMembers = 20
		rules(o).Reactions.MaxEmojis = 2
	})
	ctx := t.Context()
	alice := caller("alice")
	var users []string
	for i := range 8 {
		users = append(users, fmt.Sprintf("u%d", i))
	}
	g, err := fx.svc.CreateGroup(ctx, alice, chats.GroupInput{Name: "Team", MemberIDs: users})
	if err != nil {
		t.Fatal(err)
	}
	id := g.Conversation.ID
	m := fx.send(t, alice, id, "1", "one")
	var wg sync.WaitGroup
	for i, u := range users {
		wg.Go(func() {
			for round := range 3 {
				var again sync.WaitGroup
				for _, emoji := range []string{thumb, []string{heart, laugh}[i%2]} {
					for range 2 { // each call twice at once, as an impatient client retries
						again.Go(func() {
							var err error
							if round == 1 {
								_, err = fx.svc.RemoveReaction(ctx, caller(u), id, m.Seq, emoji)
							} else {
								_, err = fx.svc.AddReaction(ctx, caller(u), id, m.Seq, emoji)
							}
							if err != nil && !errors.Is(err, chat.ErrTooManyReactions) {
								t.Error(err)
							}
						})
					}
				}
				again.Wait()
			}
		})
	}
	wg.Wait()
	r, err := fx.svc.Pull(ctx, alice, id, m.Seq, 200, false)
	if err != nil || r.HasMore {
		t.Fatal(err)
	}
	last := map[string]int{}
	held := map[string]map[string]bool{}
	for i, e := range r.Messages {
		if e.Seq != m.Seq+int64(i) {
			t.Fatalf("seq %d at %d", e.Seq, i)
		}
		if c := e.Content.Reaction; c != nil {
			if held[c.Emoji] == nil {
				held[c.Emoji] = map[string]bool{}
			}
			if held[c.Emoji][e.SenderID] != c.Removed {
				t.Errorf("%s changes %s twice the same way", e.SenderID, c.Emoji)
			}
			held[c.Emoji][e.SenderID] = !c.Removed
			last[c.Emoji] = c.Count
		}
	}
	now := r.Messages[0].Reactions
	if len(now) > 2 || len(now) == 0 {
		t.Errorf("%d emoji on the message", len(now))
	}
	for _, c := range now {
		if last[c.Emoji] != c.Count {
			t.Errorf("%s: the last event says %d, the message %d", c.Emoji, last[c.Emoji], c.Count)
		}
		delete(last, c.Emoji)
	}
	for emoji, n := range last {
		if n != 0 {
			t.Errorf("%s: the last event says %d, the message none", emoji, n)
		}
	}
}

func TestReactionsSurviveFailures(t *testing.T) {
	fx := reacting(t, nil)
	ctx := t.Context()
	alice, bob := caller("alice"), caller("bob")
	d, err := fx.svc.CreateDirect(ctx, alice, "bob")
	if err != nil {
		t.Fatal(err)
	}
	id := d.Conversation.ID
	m := fx.send(t, alice, id, "1", "one")
	fx.faults(t, "AddReaction", func() error { _, err := fx.svc.AddReaction(ctx, bob, id, m.Seq, thumb); return err })
	fx.faults(t, "Pull", func() error { _, err := fx.svc.Pull(ctx, bob, id, 0, 0, false); return err })
	fx.faults(t, "Search", func() error { _, _, err := fx.svc.Search(ctx, bob, words("one")); return err })
	fx.faults(t, "ListReactions", func() error { _, _, err := fx.svc.ListReactions(ctx, bob, id, m.Seq, "", 0, ""); return err })
	fx.faults(t, "RemoveReaction", func() error { _, err := fx.svc.RemoveReaction(ctx, bob, id, m.Seq, thumb); return err })
	if n := len(fx.events.messages); n != 3 {
		t.Errorf("%d messages staged, want the text and two events", n)
	}
	// The app's backend ends the pair's contact: no reactions either, but
	// taking back.
	if _, err := fx.svc.AddReaction(ctx, bob, id, m.Seq, thumb); err != nil {
		t.Fatal(err)
	}
	if _, _, err := fx.svc.SetDirectAccess(ctx, chats.Admin{App: "app"}, "alice", "bob", false, 1); err != nil {
		t.Fatal(err)
	}
	_, err = fx.svc.AddReaction(ctx, bob, id, m.Seq, heart)
	wantErr(t, "denied", err, chat.ErrContactDenied)
	if _, err := fx.svc.RemoveReaction(ctx, bob, id, m.Seq, thumb); err != nil {
		t.Errorf("take back when denied: %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := fx.svc.AddReaction(cancelled, bob, id, m.Seq, thumb); err == nil {
		t.Error("a call given up")
	}
}
