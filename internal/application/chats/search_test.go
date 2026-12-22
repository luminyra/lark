//go:build integration

package chats_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/lark/internal/adapter/persistence"
	"github.com/luminyra/lark/internal/adapter/persistence/dbtest"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
)

// searchFixture is a fixture with search on, and its database.
type searchFixture struct {
	*fixture
	db *cask.DB
}

func searching(t *testing.T, change func(*chats.Options)) searchFixture {
	t.Helper()
	db := dbtest.DB(t)
	store := persistence.New(db, persistence.Indexed(true))
	fx := setup(t, func(o *chats.Options) {
		o.Store = faultyStore{next: store, f: o.Store.(faultyStore).f}
		o.Search = chats.SearchRules{Enabled: true, Timeout: time.Minute}
		if change != nil {
			change(o)
		}
	})
	fx.store = store
	return searchFixture{fx, db}
}

// texts returns the texts that a search finds, in its order.
func (fx searchFixture) texts(t *testing.T, c chats.Caller, in chats.SearchInput) []string {
	t.Helper()
	found, next, err := fx.svc.Search(t.Context(), c, in)
	if err != nil || next != "" {
		t.Fatalf("search %q: next page %q, %v", in.Query, next, err)
	}
	var out []string
	for _, f := range found {
		if len(f.Highlights) == 0 {
			t.Errorf("search %q: %q has no highlight", in.Query, f.Message.Content.Text)
		}
		out = append(out, f.Message.Content.Text)
	}
	return out
}

func (fx searchFixture) finds(t *testing.T, what string, c chats.Caller, in chats.SearchInput, want ...string) {
	t.Helper()
	if got := fx.texts(t, c, in); !slices.Equal(got, want) {
		t.Errorf("%s: %s finds %q for %q, want %q", what, c.User, got, in.Query, want)
	}
}

func words(q string) chats.SearchInput { return chats.SearchInput{Query: q} }

func TestSearchMatches(t *testing.T) {
	fx := searching(t, nil)
	alice, bob := caller("alice"), caller("bob")
	d, err := fx.svc.CreateDirect(t.Context(), alice, "bob")
	if err != nil {
		t.Fatal(err)
	}
	id := d.Conversation.ID
	for i, s := range []string{
		"明天讨论数据库迁移", "The deployment queries are SLOW", "数据的库存", "Café 数据库 v2", `it's a \ 'quoted' path C:\temp`, "👍",
	} {
		fx.send(t, alice, id, strconv.Itoa(i), s)
	}
	for q, want := range map[string][]string{
		"数据库":                {"Café 数据库 v2", "明天讨论数据库迁移"},
		"库":                  {"Café 数据库 v2", "数据的库存", "明天讨论数据库迁移"},
		"数据 迁移":              {"明天讨论数据库迁移"},
		"slow query":         {"The deployment queries are SLOW"},
		"cafe ｖ２":            {"Café 数据库 v2"},
		"deploy":             nil,
		"据的库":                {"数据的库存"},
		"迁移数据库":              nil,
		`'quoted' \ temp`:    {`it's a \ 'quoted' path C:\temp`},
		"a & !b | (c:*) <->": nil,
	} {
		fx.finds(t, "words", bob, words(q), want...)
	}
	if id2 := fmt.Sprint("c:", id); len(fx.texts(t, bob, words(id2))) != 0 {
		t.Error("the conversation's own term is searchable")
	}
}

func TestSearchFields(t *testing.T) {
	fx := searching(t, nil)
	ctx, alice := t.Context(), caller("alice")
	d, err := fx.svc.CreateDirect(ctx, alice, "bob")
	if err != nil {
		t.Fatal(err)
	}
	id := d.Conversation.ID
	_, _, err = fx.svc.Send(ctx, alice, chats.SendInput{ConversationID: id, ClientMsgID: "img", Kind: chat.Image, Content: chat.Content{
		Attachment: &chat.Attachment{Key: fmt.Sprintf("app/%d/keyword", id), Name: "预算表.png", Caption: "the budget 预算"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = fx.svc.Send(ctx, alice, chats.SendInput{ConversationID: id, ClientMsgID: "card", Kind: chat.Custom, Content: chat.Content{
		Custom: &chat.CustomContent{Type: "poll", Data: []byte("hiddenword"), FallbackText: "投票 budget"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	found, _, err := fx.svc.Search(ctx, alice, words("预算"))
	if err != nil || len(found) != 1 || !slices.Equal(found[0].Highlights, []chat.Highlight{{Field: chat.FieldCaption, Start: 11, End: 13}, {Field: chat.FieldFileName, Start: 0, End: 2}}) {
		t.Fatalf("attachment: %+v, %v", found, err)
	}
	found, _, err = fx.svc.Search(ctx, alice, words("budget"))
	if err != nil || len(found) != 2 || found[0].Message.Kind != chat.Custom || found[0].Highlights[0].Field != chat.FieldFallbackText {
		t.Fatalf("both: %+v, %v", found, err)
	}
	for _, q := range []string{"keyword", "hiddenword", "poll"} {
		if found, _, err := fx.svc.Search(ctx, alice, words(q)); err != nil || len(found) != 0 {
			t.Errorf("%s: %+v, %v", q, found, err)
		}
	}
	// System messages are not found, though they hold a name.
	if _, err := fx.svc.CreateGroup(ctx, alice, chats.GroupInput{Name: "Budget", MemberIDs: []string{"bob"}}); err != nil {
		t.Fatal(err)
	}
	if found, _, err := fx.svc.Search(ctx, alice, words("budget")); err != nil || len(found) != 2 {
		t.Errorf("with a system message: %+v, %v", found, err)
	}
}

// TestSearchVisibility checks that a search finds what Pull gives the same
// member, through each thing that changes it.
func TestSearchVisibility(t *testing.T) {
	fx := searching(t, nil)
	ctx := t.Context()
	alice, bob, carol, dave := caller("alice"), caller("bob"), caller("carol"), caller("dave")
	g, err := fx.svc.CreateGroup(ctx, alice, chats.GroupInput{Name: "Team", MemberIDs: []string{"bob"}})
	if err != nil {
		t.Fatal(err)
	}
	id := g.Conversation.ID
	in := func(c int64) chats.SearchInput { return chats.SearchInput{Query: "茶", ConversationID: c} }
	both := func(what string, c chats.Caller, want ...string) {
		t.Helper()
		fx.finds(t, what, c, words("茶"), want...)
		if _, err := fx.svc.Get(t.Context(), c, id); err == nil {
			fx.finds(t, what+", in the group", c, in(id), want...)
		}
	}
	fx.send(t, alice, id, "1", "茶一")
	both("before carol", bob, "茶一")

	// A member who joins later sees nothing from before.
	if _, err := fx.svc.AddMembers(ctx, alice, id, []string{"carol"}); err != nil {
		t.Fatal(err)
	}
	both("on joining", carol)
	second := fx.send(t, bob, id, "2", "茶二")
	both("after joining", carol, "茶二")
	both("after joining", bob, "茶二", "茶一")

	// A stranger finds nothing, and may not name the conversation; nor may
	// a user of the same ID in another app.
	both("a stranger", dave)
	_, _, err = fx.svc.Search(ctx, dave, in(id))
	wantErr(t, "a stranger names it", err, chat.ErrNotMember)
	other := chats.Caller{App: "other", User: "bob"}
	both("another app", other)
	_, _, err = fx.svc.Search(ctx, other, in(id))
	wantErr(t, "another app names it", err, chat.ErrNotFound)
	_, _, err = fx.svc.Search(ctx, bob, in(id+99))
	wantErr(t, "no such conversation", err, chat.ErrNotFound)
	if _, _, err := fx.svc.Send(ctx, other, chats.SendInput{PeerID: "alice", Draft: text("1", "别家的茶")}); err != nil {
		t.Fatal(err)
	}
	both("another app's own", other, "别家的茶")
	both("another app's own", alice, "茶二", "茶一")

	// Clearing history hides it from the one who cleared.
	if _, err := fx.svc.ClearHistory(ctx, bob, id, second.Seq); err != nil {
		t.Fatal(err)
	}
	third := fx.send(t, alice, id, "3", "茶三")
	both("after clearing", bob, "茶三")
	both("another's clearing", carol, "茶三", "茶二")

	// An edit is found by its new words, as the message it changed.
	if _, err := fx.svc.Edit(ctx, bob, id, second.Seq, chats.EditInput{Text: "咖啡二"}); err != nil {
		t.Fatal(err)
	}
	both("after an edit", carol, "茶三")
	fx.finds(t, "after an edit", carol, words("咖啡"), "咖啡二")
	fx.finds(t, "an edit of what he cleared", bob, words("咖啡"))
	found, _, err := fx.svc.Search(ctx, carol, words("咖啡"))
	if err != nil || found[0].Message.Seq != second.Seq || found[0].Message.Kind != chat.Text || found[0].Message.EditedAt.IsZero() {
		t.Errorf("edited: %+v, %v", found, err)
	}

	// A recalled message is gone, edited or not.
	if _, err := fx.svc.Recall(ctx, bob, id, second.Seq); err != nil {
		t.Fatal(err)
	}
	fx.finds(t, "after a recall", carol, words("咖啡"))
	if _, err := fx.svc.Recall(ctx, alice, id, third.Seq); err != nil {
		t.Fatal(err)
	}
	both("after another recall", carol)
	both("after another recall", alice, "茶一")
	terms, err := fx.db.Get[int](ctx, "SELECT count(*) FROM messages WHERE terms IS NOT NULL AND (recalled OR kind NOT BETWEEN 1 AND 6)")
	if err != nil || terms != 0 {
		t.Errorf("%d messages that no search may find keep their terms, %v", terms, err)
	}

	// Hiding a conversation keeps its messages findable; leaving does not,
	// nor does coming back.
	fx.send(t, alice, id, "4", "茶四")
	if err := fx.svc.Hide(ctx, carol, id); err != nil {
		t.Fatal(err)
	}
	both("hidden", carol, "茶四")
	if err := fx.svc.Leave(ctx, carol, id); err != nil {
		t.Fatal(err)
	}
	both("after leaving", carol)
	_, _, err = fx.svc.Search(ctx, carol, in(id))
	wantErr(t, "a former member names it", err, chat.ErrNotMember)
	if _, err := fx.svc.AddMembers(ctx, alice, id, []string{"carol"}); err != nil {
		t.Fatal(err)
	}
	both("back again", carol)
	fx.send(t, bob, id, "5", "茶五")
	both("back again", carol, "茶五")

	// An anonymized sender's messages are found without their sender, and
	// no longer by it.
	fx.finds(t, "by sender", alice, chats.SearchInput{Query: "茶", SenderID: "bob"}, "茶五")
	if err := fx.svc.UserDeleted(ctx, "app", "bob", time.Now()); err != nil {
		t.Fatal(err)
	}
	fx.finds(t, "by an anonymized sender", alice, chats.SearchInput{Query: "茶", SenderID: "bob"})
	found, _, err = fx.svc.Search(ctx, alice, words("茶五"))
	if err != nil || len(found) != 1 || found[0].Message.SenderID != "" {
		t.Errorf("anonymized: %+v, %v", found, err)
	}
	both("a deleted user", bob)

	// Disbanding ends it.
	if err := fx.svc.Disband(ctx, alice, id); err != nil {
		t.Fatal(err)
	}
	both("disbanded", carol)
}

func TestSearchFiltersAndPages(t *testing.T) {
	fx := searching(t, nil)
	ctx := t.Context()
	alice, bob := caller("alice"), caller("bob")
	var ids []int64
	for _, name := range []string{"A", "B", "C"} {
		g, err := fx.svc.CreateGroup(ctx, alice, chats.GroupInput{Name: name, MemberIDs: []string{"bob"}})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, g.Conversation.ID)
	}
	var all []int64
	for i := range 12 {
		m := fx.send(t, []chats.Caller{alice, bob}[i%2], ids[i%3], strconv.Itoa(i), "tea "+strconv.Itoa(i))
		all = append(all, m.ID)
		// A minute between messages, for the filter by time.
		if _, err := fx.db.Exec(ctx, "UPDATE messages SET created_at = @at WHERE id = @id", cask.Args{"id": m.ID, "at": time.Unix(int64(i)*60, 0)}); err != nil {
			t.Fatal(err)
		}
	}
	slices.Reverse(all)
	for _, size := range []int{1, 5, 12, 50} {
		var got []int64
		token := ""
		for {
			found, next, err := fx.svc.Search(ctx, alice, chats.SearchInput{Query: "tea", Size: size, Token: token})
			if err != nil || len(found) == 0 || len(found) > size {
				t.Fatalf("a page of %d: %d, %v", size, len(found), err)
			}
			for _, f := range found {
				got = append(got, f.Message.ID)
			}
			if next == "" {
				break
			}
			// What arrives meanwhile does not shift the pages.
			if len(got) == size && size < 12 {
				fx.send(t, bob, ids[0], "late"+strconv.Itoa(size), "teapots, not that word")
			}
			token = next
		}
		if !slices.Equal(got, all) {
			t.Errorf("pages of %d: %v, want %v", size, got, all)
		}
	}
	count := func(what string, in chats.SearchInput, want int) {
		t.Helper()
		in.Query = "tea"
		found, _, err := fx.svc.Search(ctx, bob, in)
		if err != nil || len(found) != want {
			t.Errorf("%s: %d, %v, want %d", what, len(found), err, want)
		}
	}
	count("a conversation", chats.SearchInput{ConversationID: ids[1]}, 4)
	count("a sender", chats.SearchInput{SenderID: "alice"}, 6)
	count("a sender in a conversation", chats.SearchInput{SenderID: "alice", ConversationID: ids[1]}, 2)
	count("a kind", chats.SearchInput{Kinds: []chat.Kind{chat.Text, chat.File}}, 12)
	count("another kind", chats.SearchInput{Kinds: []chat.Kind{chat.File}}, 0)
	count("from", chats.SearchInput{From: time.Unix(600, 0)}, 2)
	count("until", chats.SearchInput{Until: time.Unix(120, 0)}, 2)
	count("between", chats.SearchInput{From: time.Unix(60, 0), Until: time.Unix(240, 0)}, 3)

	for what, in := range map[string]chats.SearchInput{
		"nothing to search": {Query: "?!"},
		"a kind of event":   {Query: "tea", Kinds: []chat.Kind{chat.System}},
		"times":             {Query: "tea", From: time.Unix(2, 0), Until: time.Unix(1, 0)},
		"size":              {Query: "tea", Size: -1},
		"conversation":      {Query: "tea", ConversationID: -1},
		"sender":            {Query: "tea", SenderID: strings.Repeat("x", 1000)},
		"token":             {Query: "tea", Token: "%"},
		"another token":     {Query: "tea", Token: "e30"},
	} {
		_, _, err := fx.svc.Search(ctx, alice, in)
		wantErr(t, what, err, chat.ErrInvalid)
	}
}

func TestSearchRefusals(t *testing.T) {
	limit := &limiter{allow: false}
	fx := searching(t, func(o *chats.Options) { o.SearchLimit = limit })
	_, _, err := fx.svc.Search(t.Context(), caller("alice"), words("tea"))
	wantErr(t, "limited", err, chat.ErrRateLimited)
	limit.allow = true
	d, err := fx.svc.CreateDirect(t.Context(), caller("alice"), "bob")
	if err != nil {
		t.Fatal(err)
	}
	fx.send(t, caller("alice"), d.Conversation.ID, "1", "tea")
	fx.faults(t, "Search", func() error {
		_, _, err := fx.svc.Search(t.Context(), caller("bob"), chats.SearchInput{Query: "tea", ConversationID: d.Conversation.ID})
		return err
	})

	off := setup(t, nil)
	_, _, err = off.svc.Search(t.Context(), caller("alice"), words("tea"))
	wantErr(t, "off", err, chat.ErrSearchOff)

	// The time is up before the statement starts, and a caller who gives
	// up is told so instead.
	slow := searching(t, func(o *chats.Options) { o.Search.Timeout = time.Nanosecond })
	_, _, err = slow.svc.Search(t.Context(), caller("alice"), words("tea"))
	wantErr(t, "too broad", err, chat.ErrSearchTooBroad)
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := fx.svc.Search(gone, caller("alice"), words("tea")); err == nil || errors.Is(err, chat.ErrSearchTooBroad) {
		t.Errorf("a caller who gave up: %v", err)
	}
}

// TestIndexMessages turns search on for messages from before it, with
// several replicas indexing while members send, edit and recall.
func TestIndexMessages(t *testing.T) {
	fx := searching(t, nil)
	ctx := t.Context()
	alice, bob := caller("alice"), caller("bob")
	before, err := chats.New(chats.Options{Store: persistence.New(fx.db), IDs: &ids{f: fx.f, last: 1000}, Events: fx.events, RecallWindow: time.Hour, EditWindow: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	d, err := before.CreateDirect(ctx, alice, "bob")
	if err != nil {
		t.Fatal(err)
	}
	id := d.Conversation.ID
	const n = 60
	for i := range n {
		if _, _, err := before.Send(ctx, alice, chats.SendInput{ConversationID: id, Draft: text(strconv.Itoa(i), "old tea "+strconv.Itoa(i))}); err != nil {
			t.Fatal(err)
		}
	}
	fx.finds(t, "not indexed yet", bob, words("tea"))

	fx.f.arm(1)
	if _, err := fx.svc.IndexMessages(ctx, 7); !errors.Is(err, errInjected) {
		t.Fatalf("a failure: %v", err)
	}
	fx.f.disarm()
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			for {
				done, err := fx.svc.IndexMessages(ctx, 7)
				if err != nil {
					t.Error(err)
				}
				if done == 0 {
					return
				}
			}
		})
	}
	wg.Go(func() {
		for seq := int64(1); seq <= n; seq++ {
			// Replicas with search on and off take turns; either's edit may
			// not leave the old terms.
			svc := []*chats.Service{fx.svc, before}[seq%2]
			if seq%3 == 0 {
				if _, err := svc.Recall(ctx, alice, id, seq); err != nil {
					t.Error(err)
				}
				continue
			}
			if _, err := svc.Edit(ctx, alice, id, seq, chats.EditInput{Text: "new coffee " + strconv.FormatInt(seq, 10)}); err != nil {
				t.Error(err)
			}
		}
	})
	wg.Wait()
	for {
		done, err := fx.svc.IndexMessages(ctx, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if done == 0 {
			break
		}
	}
	fx.finds(t, "every old text", bob, words("tea"))
	found, next, err := fx.svc.Search(ctx, bob, chats.SearchInput{Query: "coffee", Size: 50})
	if err != nil || len(found) != n*2/3 || next != "" {
		t.Fatalf("new texts: %d, %q, %v", len(found), next, err)
	}
	if done, err := fx.svc.IndexMessages(ctx, 10); err != nil || done != 0 {
		t.Fatalf("again: %d, %v", done, err)
	}
}
