//go:build integration

package e2e

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/lark/event"
	"google.golang.org/grpc/metadata"
)

// TestAgentMembers runs a group of people, an agent of the backend's own
// (agent:helper) and one of ward's machines, in an app whose backend adds
// the members and whose mentions must be members', with attributes naming
// the agent.
func TestAgentMembers(t *testing.T) {
	t.Parallel()
	e := start(t, settings{
		app:      `group_additions = "admin"`,
		messages: `strict_mentions = true`,
		users:    `machine_prefixes = ["machine_", "agent:"]`,
		extra:    "\n[events]\nenabled = true\ninterval = \"100ms\"\n",
	})
	const agent, machine = "agent:helper", "machine_0f1e2d3c-4b5a-6978-8796-a5b4c3d2e1f0"
	e.ward.setTargets("alice", target("a1", "fcm", "tok-alice", ""))
	e.ward.setTargets("bob", target("b1", "fcm", "tok-bob", ""))
	// Were ward to hold tokens for them, machines get no notifications.
	e.ward.setTargets(agent, target("h1", "fcm", "tok-agent", ""))
	e.ward.setTargets(machine, target("m1", "fcm", "tok-machine", ""))

	g := e.group("alice")
	id := g.GetConversationId()
	path := func(s string) string { return fmt.Sprintf("/v1/conversations/%d%s", id, s) }
	if status, problem := e.api("alice", http.MethodPost, path("/members"), &chatv1.AddMembersRequest{UserIds: []string{agent}}, nil); reason(problem) != "LARK_FORBIDDEN" {
		t.Fatalf("the owner adds: %d %v", status, problem)
	}
	b := e.backend("agents")
	admin, ctx := e.admin(appID, "")
	added, err := admin.AddMembers(ctx, &chatv1.AdminServiceAddMembersRequest{ConversationId: id, UserIds: []string{"bob", agent, machine}})
	if err != nil || len(added.GetAddedIds()) != 3 {
		t.Fatalf("backend adds: %v %v", added, err)
	}
	set, err := admin.SetConversationAttributes(ctx, &chatv1.SetConversationAttributesRequest{ConversationId: id, Set: map[string]string{"agent": "helper", "mode": "support"}})
	if err != nil || set.GetSeq() == 0 || len(set.GetAttributes()) != 2 {
		t.Fatalf("set attributes: %v %v", set, err)
	}
	read, err := admin.GetConversationAttributes(ctx, &chatv1.GetConversationAttributesRequest{ConversationId: id})
	if err != nil || !maps.Equal(read.GetAttributes(), set.GetAttributes()) {
		t.Fatalf("read attributes: %v %v", read, err)
	}
	// No notification for the backend's metadata.
	e.push.none(t, 300*time.Millisecond)

	// Mentions must be members'; the agent is one.
	if err := e.call("alice", "a1", chatv1.Command_COMMAND_SEND_MESSAGE, &chatv1.SendMessageRequest{
		ConversationId: id, ClientMsgId: "m0", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "@other", Mentions: []string{"agent:other"},
	}, nil); code(err) != "LARK_INVALID_ARGUMENT" {
		t.Fatalf("mentioning a stranger: %v", err)
	}
	var question chatv1.SendMessageResponse
	e.must("alice", "a1", chatv1.Command_COMMAND_SEND_MESSAGE, &chatv1.SendMessageRequest{
		ConversationId: id, ClientMsgId: "m1", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "@helper why?", Mentions: []string{agent},
	}, &question)
	if got := e.push.tokens(t, 1); !slices.Equal(got, []string{"fcm:tok-bob"}) {
		t.Fatalf("pushed to %v", got)
	}

	// The backend answers as the agent, with a signed identity, as the
	// SDK's As does, and the agent reads.
	chat := e.chat()
	asAgent := metadata.NewOutgoingContext(t.Context(), e.signed(agent))
	answer, err := chat.SendMessage(asAgent, &chatv1.SendMessageRequest{
		ConversationId: id, ClientMsgId: "a1", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "because", ReplyToSeq: question.GetMessage().GetSeq(),
	})
	if err != nil || answer.GetMessage().GetSenderId() != agent {
		t.Fatalf("agent answers: %v %v", answer, err)
	}
	if got := e.push.tokens(t, 2); !slices.Equal(got, []string{"fcm:tok-alice", "fcm:tok-bob"}) {
		t.Fatalf("pushed to %v", got)
	}
	marked, err := chat.MarkRead(asAgent, &chatv1.MarkReadRequest{ConversationId: id, Seq: answer.GetMessage().GetSeq()})
	if err != nil || marked.GetReadSeq() != answer.GetMessage().GetSeq() {
		t.Fatalf("agent reads: %v %v", marked, err)
	}

	// Ward's machine calls with its own access token.
	asMachine := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+e.ward.token(machine, "m1"))
	if _, err := chat.SendMessage(asMachine, &chatv1.SendMessageRequest{ConversationId: id, ClientMsgId: "x1", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "logged"}); err != nil {
		t.Fatalf("machine sends: %v", err)
	}
	if got := e.push.tokens(t, 2); !slices.Equal(got, []string{"fcm:tok-alice", "fcm:tok-bob"}) {
		t.Fatalf("pushed to %v", got)
	}
	e.push.none(t, 300*time.Millisecond)

	// Members see the attributes and list by them.
	var conv chatv1.Conversation
	e.must("bob", "b1", chatv1.Command_COMMAND_GET_CONVERSATION, &chatv1.GetConversationRequest{ConversationId: id}, &conv)
	if conv.GetAttributes()["agent"] != "helper" {
		t.Fatalf("bob's conversation %v", &conv)
	}
	var listed chatv1.ListConversationsResponse
	if status, problem := e.api("bob", http.MethodGet, "/v1/conversations?attribute_key=agent&attribute_value=helper", nil, &listed); status != http.StatusOK || len(listed.GetConversations()) != 1 {
		t.Fatalf("filtered list: %d %v %v", status, problem, &listed)
	}
	e.must("bob", "b1", chatv1.Command_COMMAND_LIST_CONVERSATIONS, &chatv1.ListConversationsRequest{AttributeKey: "agent", AttributeValue: "planner"}, &listed)
	if len(listed.GetConversations()) != 0 {
		t.Fatalf("no match: %v", &listed)
	}
	if err := e.call("bob", "b1", chatv1.Command_COMMAND_LIST_CONVERSATIONS, &chatv1.ListConversationsRequest{AttributeKey: "agent"}, nil); code(err) != "LARK_INVALID_ARGUMENT" {
		t.Fatalf("a key alone: %v", err)
	}

	// A change reaches connected devices in order with the messages.
	bob := e.connect("bob", "b1")
	changed, err := admin.SetConversationAttributes(ctx, &chatv1.SetConversationAttributesRequest{ConversationId: id, Set: map[string]string{"agent": "planner"}, Remove: []string{"mode"}})
	if err != nil {
		t.Fatal(err)
	}
	p := bob.message(changed.GetSeq())
	if sys := p.GetMessage().GetSystem(); sys.GetType() != chatv1.SystemEventType_SYSTEM_EVENT_TYPE_ATTRIBUTES_CHANGED || !maps.Equal(sys.GetAttributes(), map[string]string{"agent": "planner"}) {
		t.Fatalf("pushed %v", p)
	}
	if _, err := admin.SetConversationAttributes(ctx, &chatv1.SetConversationAttributesRequest{ConversationId: id, Set: map[string]string{"bad key": "x"}}); grpcReason(err) != "LARK_INVALID_ARGUMENT" {
		t.Fatalf("bad key: %v", err)
	}
	other, octx := e.admin("app-2", "")
	if _, err := other.GetConversationAttributes(octx, &chatv1.GetConversationAttributesRequest{ConversationId: id}); grpcReason(err) != "LARK_CONVERSATION_NOT_FOUND" {
		t.Fatalf("another app: %v", err)
	}

	// Deleting a ward user leaves the agents be.
	if status := e.webhook("user.deleted", map[string]any{"user": map[string]any{"userId": "bob"}}); status != http.StatusNoContent {
		t.Fatalf("user.deleted: %d", status)
	}
	var members chatv1.ListMembersResponse
	e.must("alice", "a1", chatv1.Command_COMMAND_LIST_MEMBERS, &chatv1.ListMembersRequest{ConversationId: id}, &members)
	var ids []string
	for _, m := range members.GetMembers() {
		ids = append(ids, m.GetUserId())
	}
	slices.Sort(ids)
	if !slices.Equal(ids, []string{agent, "alice", machine}) {
		t.Fatalf("members %v", ids)
	}

	// ward names its machine, and then deletes it: it leaves the conversation,
	// its token opens nothing there and the backend's own agent stays.
	e.event("machine.updated", map[string]any{"machine": map[string]any{"machineId": machine, "displayName": "Helper"}})
	eventually(t, "the machine's name in a notification", func() bool {
		if _, err := chat.SendMessage(asMachine, &chatv1.SendMessageRequest{ConversationId: id, ClientMsgId: strconv.FormatInt(time.Now().UnixNano(), 10), Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "named"}); err != nil {
			t.Fatal(err)
		}
		return e.push.next(t).Notification.Body == "Helper: named"
	})
	e.event("machine.deleted", map[string]any{"machine": map[string]any{"machineId": machine}})
	eventually(t, "the machine to leave", func() bool {
		members.Reset()
		e.must("alice", "a1", chatv1.Command_COMMAND_LIST_MEMBERS, &chatv1.ListMembersRequest{ConversationId: id}, &members)
		return len(members.GetMembers()) == 2 && !slices.ContainsFunc(members.GetMembers(), func(m *chatv1.Member) bool { return m.GetUserId() == machine })
	})
	e.must("alice", "a1", chatv1.Command_COMMAND_GET_CONVERSATION, &chatv1.GetConversationRequest{ConversationId: id}, &conv)
	if conv.GetMemberCount() != 2 {
		t.Fatalf("%d members are counted", conv.GetMemberCount())
	}
	if _, err := chat.SendMessage(asMachine, &chatv1.SendMessageRequest{ConversationId: id, ClientMsgId: "x9", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "late"}); err == nil {
		t.Fatal("a deleted machine sends")
	}

	// Other backends hear the attributes change.
	heard := b.wait(1)
	eventually(t, "attributes events", func() bool {
		heard = b.wait(1)
		n := 0
		for _, h := range heard {
			if h.t == event.ConversationAttributesChanged {
				n++
			}
		}
		return n == 2
	})
	for _, h := range heard {
		if h.t == event.ConversationAttributesChanged && h.conv.Attributes["agent"] == "" {
			t.Errorf("attributes event %+v", h.conv)
		}
	}
}
