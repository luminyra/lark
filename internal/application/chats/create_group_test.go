//go:build integration

package chats_test

import (
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
)

func named(id string, members ...string) chats.GroupInput {
	return chats.GroupInput{Name: "Team", MemberIDs: members, ClientGroupID: id}
}

func TestCreateGroupOnce(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()
	alice, bob := caller("alice"), caller("bob")
	first, err := fx.svc.CreateGroup(ctx, alice, named("g-1", "bob", "carol"))
	if err != nil {
		t.Fatal(err)
	}
	id := first.Conversation.ID
	posted, head := len(fx.events.messages), last(t, fx, "alice")

	// Whatever else the retry says, it is the first group, as it is now.
	name := "Crew"
	if _, err := fx.svc.UpdateGroup(ctx, alice, id, &name, nil); err != nil {
		t.Fatal(err)
	}
	again, err := fx.svc.CreateGroup(ctx, alice, chats.GroupInput{Name: "Other", MemberIDs: []string{"dave"}, ClientGroupID: "g-1"})
	if err != nil || again.Conversation.ID != id || again.Conversation.Name != "Crew" || again.Conversation.MemberCount != 3 || again.Member.Role != chat.Owner {
		t.Fatalf("again %+v, %v", again, err)
	}
	if len(fx.events.messages) != posted+1 || last(t, fx, "alice") != head {
		t.Error("the retry posted or logged something")
	}
	_, err = fx.svc.Get(ctx, caller("dave"), id)
	wantErr(t, "dave", err, chat.ErrNotMember)
	// An invalid retry is refused like any other.
	_, err = fx.svc.CreateGroup(ctx, alice, chats.GroupInput{ClientGroupID: "g-1"})
	wantErr(t, "no name", err, chat.ErrInvalid)

	// The ID is alice's, in her app: others' are their own, and none is new
	// each time.
	seen := map[int64]string{id: "alice"}
	for _, c := range []struct {
		who string
		by  chats.Caller
		in  chats.GroupInput
	}{
		{"bob", bob, named("g-1")},
		{"alice of another app", chats.Caller{App: "other", User: "alice"}, named("g-1")},
		{"another ID", alice, named("g-2")},
		{"no ID", alice, named("")},
		{"no ID again", alice, named("")},
	} {
		v, err := fx.svc.CreateGroup(ctx, c.by, c.in)
		if err != nil || seen[v.Conversation.ID] != "" {
			t.Errorf("%s: group %d of %q, %v", c.who, v.Conversation.ID, seen[v.Conversation.ID], err)
		}
		seen[v.Conversation.ID] = c.who
	}

	// She left it: it is not made again, and not shown to her.
	if err := fx.svc.Leave(ctx, alice, id); err != nil {
		t.Fatal(err)
	}
	_, err = fx.svc.CreateGroup(ctx, alice, named("g-1"))
	wantErr(t, "left", err, chat.ErrNotMember)
	// Gone, it is not made again either, until the ID is forgotten.
	if err := fx.svc.Disband(ctx, bob, id); err != nil {
		t.Fatal(err)
	}
	_, err = fx.svc.CreateGroup(ctx, alice, named("g-1"))
	wantErr(t, "disbanded", err, chat.ErrGroupDisbanded)
}

func last(t *testing.T, fx *fixture, user string) int64 {
	t.Helper()
	seq, err := fx.store.LastChange(t.Context(), "app", user)
	if err != nil {
		t.Fatal(err)
	}
	return seq
}

// TestGroupIDsAreForgotten checks that the ID of a disbanded group is kept
// for GroupIDRetention, and that of a group that exists for as long as it
// does, or until its creator is deleted.
func TestGroupIDsAreForgotten(t *testing.T) {
	fx := setup(t, func(o *chats.Options) { o.GroupIDRetention = time.Hour })
	ctx := t.Context()
	alice := caller("alice")
	kept, err := fx.svc.CreateGroup(ctx, alice, named("kept", "bob"))
	if err != nil {
		t.Fatal(err)
	}
	gone, err := fx.svc.CreateGroup(ctx, alice, named("gone"))
	if err != nil {
		t.Fatal(err)
	}
	// Its last member leaves, which disbands it as Disband does.
	if err := fx.svc.Leave(ctx, alice, gone.Conversation.ID); err != nil {
		t.Fatal(err)
	}
	if err := fx.svc.Housekeep(ctx); err != nil {
		t.Fatal(err)
	}
	_, err = fx.svc.CreateGroup(ctx, alice, named("gone"))
	wantErr(t, "within the retention", err, chat.ErrGroupDisbanded)
	now, err := fx.store.Now(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := fx.store.DeleteGroupClaimsBefore(ctx, now.Add(time.Second)); err != nil || n != 1 {
		t.Fatalf("forgot %d, %v", n, err)
	}
	if v, err := fx.svc.CreateGroup(ctx, alice, named("gone")); err != nil || v.Conversation.ID == gone.Conversation.ID {
		t.Errorf("after the retention: %+v, %v", v, err)
	}
	if v, err := fx.svc.CreateGroup(ctx, alice, named("kept")); err != nil || v.Conversation.ID != kept.Conversation.ID {
		t.Errorf("kept: %+v, %v", v, err)
	}
	if err := fx.svc.UserDeleted(ctx, "app", "alice", time.Now()); err != nil {
		t.Fatal(err)
	}
	if v, err := fx.svc.CreateGroup(ctx, alice, named("kept")); err != nil || v.Conversation.ID == kept.Conversation.ID {
		t.Errorf("a deleted user's ID: %+v, %v", v, err)
	}
}

func TestAdminCreatesGroups(t *testing.T) {
	fx := setup(t, func(o *chats.Options) {
		o.Apps = map[string]chats.AppPolicy{"app": {AdminAdditions: true}}
		o.Attributes = chat.AttributeLimits{MaxCount: 2}
	})
	ctx := t.Context()
	attributes := map[string]string{"topic": "billing", "ticket": "42"}
	c, duplicate, err := fx.svc.AdminCreateGroup(ctx, admin, "alice", named("t-42", "bob", "bob", "alice"), attributes)
	if err != nil || duplicate || c.OwnerID != "alice" || c.MemberCount != 2 || !maps.Equal(c.Attributes, attributes) {
		t.Fatalf("created %+v, %v, %v", c, duplicate, err)
	}
	// One message tells of all of it, and so does the members' log.
	if len(fx.events.messages) != 1 {
		t.Fatalf("%d messages", len(fx.events.messages))
	}
	if m := fx.events.messages[0].Message; m.SenderID != "alice" || m.Content.System.Type != chat.Created || !maps.Equal(m.Content.System.Attributes, attributes) {
		t.Errorf("message %+v", m)
	}
	changes, err := fx.store.Changes(ctx, "app", "bob", 0, 10)
	if err != nil || len(changes) != 1 || !maps.Equal(changes[0].Data.View.Conversation.Attributes, attributes) {
		t.Errorf("bob's log %+v, %v", changes, err)
	}
	if v, err := fx.svc.Get(ctx, caller("alice"), c.ID); err != nil || v.Member.Role != chat.Owner || !maps.Equal(v.Conversation.Attributes, attributes) {
		t.Errorf("alice's view %+v, %v", v, err)
	}

	// A retry finds it, for any owner, also once that owner has left; a
	// user's own IDs are apart.
	if err := fx.svc.Leave(ctx, caller("alice"), c.ID); err != nil {
		t.Fatal(err)
	}
	again, duplicate, err := fx.svc.AdminCreateGroup(ctx, admin, "carol", named("t-42"), nil)
	if err != nil || !duplicate || again.ID != c.ID || again.OwnerID != "bob" || !maps.Equal(again.Attributes, attributes) {
		t.Errorf("again %+v, %v, %v", again, duplicate, err)
	}
	if v, err := fx.svc.CreateGroup(ctx, caller("alice"), named("t-42")); err != nil || v.Conversation.ID == c.ID {
		t.Errorf("alice's own %+v, %v", v, err)
	}
	if other, duplicate, err := fx.svc.AdminCreateGroup(ctx, chats.Admin{App: "other"}, "alice", named("t-42"), nil); err != nil || duplicate || other.ID == c.ID {
		t.Errorf("another app's %+v, %v, %v", other, duplicate, err)
	}
	if err := fx.svc.Disband(ctx, caller("bob"), c.ID); err != nil {
		t.Fatal(err)
	}
	_, _, err = fx.svc.AdminCreateGroup(ctx, admin, "alice", named("t-42"), nil)
	wantErr(t, "disbanded", err, chat.ErrGroupDisbanded)

	for what, bad := range map[string]map[string]string{
		"too many": {"a": "1", "b": "2", "c": "3"}, "a key": {"a b": "1"}, "a value": {"a": ""},
	} {
		_, _, err := fx.svc.AdminCreateGroup(ctx, admin, "alice", named(""), bad)
		wantErr(t, what, err, chat.ErrInvalid)
	}
	_, _, err = fx.svc.AdminCreateGroup(ctx, admin, "alice", named("", "1", "2", "3", "4", "5"), nil)
	wantErr(t, "too large", err, chat.ErrGroupFull)
	_, _, err = fx.svc.AdminCreateGroup(ctx, admin, "alice", chats.GroupInput{}, nil)
	wantErr(t, "no name", err, chat.ErrInvalid)
}

func TestCreateGroupOnceSurvivesFailures(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()
	for _, what := range []string{"CreateGroup", "CreateGroup again"} {
		fx.faults(t, what, func() error {
			_, err := fx.svc.CreateGroup(ctx, caller("alice"), named("g", "bob"))
			return err
		})
		fx.faults(t, "Admin"+what, func() error {
			_, _, err := fx.svc.AdminCreateGroup(ctx, admin, "alice", named("g", "bob"), map[string]string{"a": "b"})
			return err
		})
	}
	if ids, err := fx.store.ConversationIDs(ctx, "app", "bob"); err != nil || len(ids) != 2 {
		t.Errorf("bob is in %v, %v", ids, err)
	}
}

// replicas returns two services over the database of one fixture, as two
// replicas of lark are.
func replicas(t *testing.T) (*fixture, [2]*chats.Service) {
	t.Helper()
	var o chats.Options
	fx := setup(t, func(options *chats.Options) { o = *options })
	second, err := chats.New(o)
	if err != nil {
		t.Fatal(err)
	}
	return fx, [2]*chats.Service{fx.svc, second}
}

// TestConcurrentCreatesMakeOneGroup creates with the same IDs from many
// callers of two replicas at once.
func TestConcurrentCreatesMakeOneGroup(t *testing.T) {
	fx, services := replicas(t)
	ctx := t.Context()
	const rounds, callers = 5, 12
	for round := range rounds {
		id := fmt.Sprint("g-", round)
		var mu sync.Mutex
		var wg sync.WaitGroup
		users, backends, fresh := map[int64]int{}, map[int64]int{}, 0
		for i := range callers {
			wg.Go(func() {
				v, err := services[i%2].CreateGroup(ctx, caller("alice"), named(id, "bob"))
				if err != nil || v.Member.Role != chat.Owner {
					t.Errorf("create: %+v, %v", v, err)
				}
				c, duplicate, err := services[i%2].AdminCreateGroup(ctx, admin, "alice", named(id, "bob"), map[string]string{"round": id})
				if err != nil || c.Attributes["round"] != id {
					t.Errorf("admin create: %+v, %v", c, err)
				}
				mu.Lock()
				defer mu.Unlock()
				users[v.Conversation.ID]++
				backends[c.ID]++
				if !duplicate {
					fresh++
				}
			})
		}
		wg.Wait()
		if len(users) != 1 || len(backends) != 1 || fresh != 1 {
			t.Fatalf("round %d: groups %v and %v, %d of them new", round, users, backends, fresh)
		}
	}
	if ids, err := fx.store.ConversationIDs(ctx, "app", "bob"); err != nil || len(ids) != 2*rounds {
		t.Errorf("bob is in %d groups, %v", len(ids), err)
	}
}

// TestCreateRacesDisband retries creating a group while it is disbanded:
// each retry finds the group or that it is gone, and none makes another.
func TestCreateRacesDisband(t *testing.T) {
	fx, services := replicas(t)
	ctx := t.Context()
	alice := caller("alice")
	for round := range 10 {
		id := fmt.Sprint("g-", round)
		g, err := fx.svc.CreateGroup(ctx, alice, named(id))
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for i := range 6 {
			wg.Go(func() {
				v, err := services[i%2].CreateGroup(ctx, alice, named(id))
				if err == nil && v.Conversation.ID != g.Conversation.ID || err != nil && !errors.Is(err, chat.ErrGroupDisbanded) {
					t.Errorf("retry: %+v, %v", v, err)
				}
			})
		}
		wg.Go(func() {
			if err := services[1].Disband(ctx, alice, g.Conversation.ID); err != nil {
				t.Error(err)
			}
		})
		wg.Wait()
		_, err = fx.svc.CreateGroup(ctx, alice, named(id))
		wantErr(t, "after", err, chat.ErrGroupDisbanded)
	}
	if ids, err := fx.store.ConversationIDs(ctx, "app", "alice"); err != nil || len(ids) != 0 {
		t.Errorf("alice is in %v, %v", ids, err)
	}
}

func TestClientGroupIDLength(t *testing.T) {
	fx := setup(t, nil)
	if _, err := fx.svc.CreateGroup(t.Context(), caller("alice"), named(strings.Repeat("g", chat.MaxClientMsgID))); err != nil {
		t.Error(err)
	}
	_, err := fx.svc.CreateGroup(t.Context(), caller("alice"), named(strings.Repeat("g", chat.MaxClientMsgID+1)))
	wantErr(t, "too long", err, chat.ErrInvalid)
}
