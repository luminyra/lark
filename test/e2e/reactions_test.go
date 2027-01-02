//go:build integration

package e2e

import (
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/lark/event"
)

const reactionsOn = "\n[reactions]\nenabled = true\nmax_per_user = 2\n\n[events]\nenabled = true\ninterval = \"100ms\"\n"

// TestReactionsOverEveryTransport reacts over pier and HTTP, and checks
// what the other members' devices are pushed, pull and sync, and what a
// backend hears.
func TestReactionsOverEveryTransport(t *testing.T) {
	t.Parallel()
	e := start(t, settings{extra: reactionsOn})
	id := e.group("alice", "bob").GetConversationId()
	alice, second := e.connect("alice", "a1"), e.connect("bob", "b2")
	bob := e.connect("bob", "b1")
	m := e.send("alice", "a1", id, "m1", "tea?")
	// Take the message's own push, which would pass for a reaction's below.
	for _, c := range []*client{second, bob} {
		c.message(m.GetSeq())
	}
	var boot chatv1.SyncResponse
	e.must("alice", "a1", chatv1.Command_COMMAND_SYNC, &chatv1.SyncRequest{}, &boot)

	var added chatv1.AddReactionResponse
	e.must("bob", "b1", chatv1.Command_COMMAND_ADD_REACTION, &chatv1.AddReactionRequest{ConversationId: id, Seq: m.GetSeq(), Emoji: "❤"}, &added)
	ev := added.GetEvent()
	if ev.GetKind() != chatv1.MessageKind_MESSAGE_KIND_REACTION || ev.GetSeq() != m.GetSeq()+1 || ev.GetTargetSeq() != m.GetSeq() || ev.GetReaction().GetEmoji() != "❤️" || ev.GetReaction().GetCount() != 1 ||
		len(added.GetReactions()) != 1 || !added.GetReactions()[0].GetMine() {
		t.Fatalf("added %v", &added)
	}
	// alice's device and bob's other one get the event, the one that
	// reacted does not.
	for _, c := range []*client{alice, second} {
		if got := c.message(ev.GetSeq()).GetMessage(); got.GetSenderId() != "bob" || got.GetReaction().GetEmoji() != "❤️" || got.GetTargetSeq() != m.GetSeq() || got.GetReactions() != nil {
			t.Fatalf("pushed %v", got)
		}
	}
	bob.quiet(chatv1.Command_COMMAND_MESSAGE_PUSH, 200*time.Millisecond)
	e.push.none(t, 200*time.Millisecond)

	// Again over HTTP: nothing happens. Then alice joins in, and bob
	// takes his back.
	path := fmt.Sprintf("/v1/conversations/%d/messages/%d", id, m.GetSeq())
	var again chatv1.AddReactionResponse
	if status, problem := e.api("bob", http.MethodPost, path+":addReaction", &chatv1.AddReactionRequest{Emoji: "❤️"}, &again); status != http.StatusOK || again.GetEvent() != nil || len(again.GetReactions()) != 1 {
		t.Fatalf("again: %d %v %v", status, problem, &again)
	}
	if status, _ := e.api("alice", http.MethodPost, path+":addReaction", &chatv1.AddReactionRequest{Emoji: "❤️"}, nil); status != http.StatusOK {
		t.Fatalf("alice: %d", status)
	}
	var list chatv1.ListReactionsResponse
	if status, _ := e.api("alice", http.MethodGet, path+"/reactions?page_size=1", nil, &list); status != http.StatusOK || len(list.GetReactions()) != 1 || list.GetReactions()[0].GetUserId() != "bob" || list.GetNextPageToken() == "" {
		t.Fatalf("list %d %v", status, &list)
	}
	e.must("alice", "a1", chatv1.Command_COMMAND_LIST_REACTIONS, &chatv1.ListReactionsRequest{ConversationId: id, Seq: m.GetSeq(), Emoji: "❤️", PageToken: list.GetNextPageToken()}, &list)
	if len(list.GetReactions()) != 1 || list.GetReactions()[0].GetUserId() != "alice" || list.GetNextPageToken() != "" {
		t.Fatalf("list %v", &list)
	}
	var removed chatv1.RemoveReactionResponse
	if status, _ := e.api("bob", http.MethodPost, path+":removeReaction", &chatv1.RemoveReactionRequest{Emoji: "❤️"}, &removed); status != http.StatusOK || !removed.GetEvent().GetReaction().GetRemoved() || removed.GetEvent().GetReaction().GetCount() != 1 {
		t.Fatalf("removed %d %v", status, &removed)
	}
	e.must("bob", "b1", chatv1.Command_COMMAND_REMOVE_REACTION, &chatv1.RemoveReactionRequest{ConversationId: id, Seq: m.GetSeq(), Emoji: "❤️"}, &removed)
	if removed.GetEvent() != nil {
		t.Fatalf("removed twice %v", &removed)
	}

	// A device that was away syncs, pulls the range, and has it all.
	var synced chatv1.SyncResponse
	e.must("alice", "a1", chatv1.Command_COMMAND_SYNC, &chatv1.SyncRequest{Cursor: boot.GetCursor()}, &synced)
	if c := synced.GetConversations(); len(c) != 1 || c[0].GetMaxSeq() != m.GetSeq()+3 {
		t.Fatalf("synced %v", &synced)
	}
	var pulled chatv1.PullMessagesResponse
	e.must("alice", "a1", chatv1.Command_COMMAND_PULL_MESSAGES, &chatv1.PullMessagesRequest{ConversationId: id, FromSeq: m.GetSeq()}, &pulled)
	var counts []int32
	for _, p := range pulled.GetMessages()[1:] {
		counts = append(counts, p.GetReaction().GetCount())
	}
	if r := pulled.GetMessages()[0].GetReactions(); len(r) != 1 || r[0].GetCount() != 1 || !r[0].GetMine() || !slices.Equal(counts, []int32{1, 2, 1}) {
		t.Fatalf("pulled %v", &pulled)
	}

	for _, c := range []struct{ emoji, code string }{{"hello", "LARK_INVALID_ARGUMENT"}, {"👍", ""}, {"😂", "LARK_TOO_MANY_REACTIONS"}} {
		err := e.call("alice", "a1", chatv1.Command_COMMAND_ADD_REACTION, &chatv1.AddReactionRequest{ConversationId: id, Seq: m.GetSeq(), Emoji: c.emoji}, &chatv1.AddReactionResponse{})
		if code(err) != c.code {
			t.Errorf("%s: %v", c.emoji, err)
		}
	}
	if status, problem := e.api("alice", http.MethodPost, path+":addReaction", &chatv1.AddReactionRequest{Emoji: "😂"}, nil); status != http.StatusBadRequest {
		t.Errorf("too many over http: %d %v", status, problem)
	}

	// Another backend hears each change, in order, once.
	var heardTypes []event.Type
	for _, h := range e.backend("reactions").wait(6) {
		if h.reaction == nil {
			continue
		}
		heardTypes = append(heardTypes, h.t)
		if r := h.reaction; r.TargetSeq != m.GetSeq() || r.Emoji == "" || r.ActorID == "" || r.Seq != h.seq {
			t.Errorf("heard %+v", r)
		}
	}
	if !slices.Equal(heardTypes, []event.Type{event.MessageReactionAdded, event.MessageReactionAdded, event.MessageReactionRemoved, event.MessageReactionAdded}) {
		t.Errorf("heard %v", heardTypes)
	}
}

func TestReactionsOff(t *testing.T) {
	t.Parallel()
	e := start(t, settings{})
	id := e.group("alice", "bob").GetConversationId()
	m := e.send("alice", "a1", id, "m1", "tea?")
	if err := e.call("bob", "b1", chatv1.Command_COMMAND_ADD_REACTION, &chatv1.AddReactionRequest{ConversationId: id, Seq: m.GetSeq(), Emoji: "👍"}, nil); code(err) != "LARK_REACTIONS_UNAVAILABLE" {
		t.Fatalf("off: %v", err)
	}
	if status, _ := e.api("bob", http.MethodPost, fmt.Sprintf("/v1/conversations/%d/messages/%d:addReaction", id, m.GetSeq()), &chatv1.AddReactionRequest{Emoji: "👍"}, nil); status != http.StatusBadRequest {
		t.Fatalf("off over http: %d", status)
	}
}
