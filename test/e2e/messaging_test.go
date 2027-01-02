//go:build integration

package e2e

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
)

func TestDirectMessages(t *testing.T) {
	t.Parallel()
	e := start(t, settings{})
	alicePhone := e.connect("alice", "a1")
	aliceLaptop := e.connect("alice", "a2")
	bob := e.connect("bob", "b1")
	// The same user ID in another app of ward's pool: pier keys its
	// connections apart, and lark's frames never reach them.
	bobElsewhere := e.connectApp("app-2", "bob", "b9")

	// The first message to a peer makes the conversation.
	var first chatv1.SendMessageResponse
	e.must("alice", "a1", chatv1.Command_COMMAND_SEND_MESSAGE, &chatv1.SendMessageRequest{
		PeerId: "bob", ClientMsgId: "m1", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "hi bob",
	}, &first)
	m := first.GetMessage()
	if m.GetSeq() != 1 || m.GetSenderId() != "alice" || m.GetText() != "hi bob" || first.GetDuplicate() {
		t.Fatalf("first message %v", &first)
	}
	got := push(bob, chatv1.Command_COMMAND_MESSAGE_PUSH, &chatv1.MessagePush{})
	if got.GetMessage().GetSeq() != 1 || got.GetConversationType() != chatv1.ConversationType_CONVERSATION_TYPE_DIRECT {
		t.Fatalf("bob got %v", got)
	}
	// The sender's other device gets it; the device it came from does not.
	push(aliceLaptop, chatv1.Command_COMMAND_MESSAGE_PUSH, &chatv1.MessagePush{})
	alicePhone.quiet(chatv1.Command_COMMAND_MESSAGE_PUSH, 200*time.Millisecond)
	bobElsewhere.quiet(chatv1.Command_COMMAND_MESSAGE_PUSH, 100*time.Millisecond)

	// The same client message ID is the same message.
	var again chatv1.SendMessageResponse
	e.must("alice", "a1", chatv1.Command_COMMAND_SEND_MESSAGE, &chatv1.SendMessageRequest{
		ConversationId: m.GetConversationId(), ClientMsgId: "m1", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "hi bob",
	}, &again)
	if !again.GetDuplicate() || again.GetMessage().GetSeq() != 1 || again.GetMessage().GetMessageId() != m.GetMessageId() {
		t.Fatalf("resend %v", &again)
	}
	bob.quiet(chatv1.Command_COMMAND_MESSAGE_PUSH, 200*time.Millisecond)

	// Bob answers; a direct conversation with the same peer is the same.
	reply := e.send("bob", "b1", m.GetConversationId(), "r1", "hello alice")
	if reply.GetSeq() != 2 {
		t.Fatalf("reply %v", reply)
	}
	var direct chatv1.Conversation
	if status, problem := e.api("bob", http.MethodPost, "/v1/conversations:direct", &chatv1.CreateDirectConversationRequest{PeerId: "alice"}, &direct); status != http.StatusOK {
		t.Fatalf("direct: %d %v", status, problem)
	}
	if direct.GetConversationId() != m.GetConversationId() || direct.GetPeerId() != "alice" || direct.GetMaxSeq() != 2 {
		t.Fatalf("direct %v", &direct)
	}

	// Unread counts and read receipts.
	e.send("alice", "a1", m.GetConversationId(), "m2", "how are you?")
	var conv chatv1.Conversation
	e.api("bob", http.MethodGet, fmt.Sprintf("/v1/conversations/%d", m.GetConversationId()), nil, &conv)
	if conv.GetMembership().GetUnreadCount() != 1 || conv.GetMembership().GetReadSeq() != 2 {
		t.Fatalf("bob before reading %v", conv.GetMembership())
	}
	var read chatv1.MarkReadResponse
	e.must("bob", "b1", chatv1.Command_COMMAND_MARK_READ, &chatv1.MarkReadRequest{ConversationId: m.GetConversationId(), Seq: 3}, &read)
	if read.GetReadSeq() != 3 || read.GetUnreadCount() != 0 {
		t.Fatalf("mark read %v", &read)
	}
	receipt := push(alicePhone, chatv1.Command_COMMAND_READ_RECEIPT, &chatv1.ReadReceipt{})
	if receipt.GetUserId() != "bob" || receipt.GetReadSeq() != 3 {
		t.Fatalf("receipt %v", receipt)
	}

	// Typing notices reach the peer at once.
	e.must("alice", "a1", chatv1.Command_COMMAND_TYPING, &chatv1.TypingRequest{ConversationId: m.GetConversationId(), Typing: true}, &chatv1.TypingResponse{})
	typing := push(bob, chatv1.Command_COMMAND_TYPING_NOTICE, &chatv1.TypingNotice{})
	if typing.GetUserId() != "alice" || !typing.GetTyping() || typing.GetExpireTime() == nil {
		t.Fatalf("typing %v", typing)
	}

	// History, forward and backward.
	var page chatv1.PullMessagesResponse
	e.must("bob", "b1", chatv1.Command_COMMAND_PULL_MESSAGES, &chatv1.PullMessagesRequest{ConversationId: m.GetConversationId(), FromSeq: 1, Limit: 2}, &page)
	if len(page.GetMessages()) != 2 || page.GetMessages()[0].GetSeq() != 1 || !page.GetHasMore() || page.GetMaxSeq() != 3 {
		t.Fatalf("forward %v", &page)
	}
	var back chatv1.PullMessagesResponse
	if status, problem := e.api("bob", http.MethodGet, fmt.Sprintf("/v1/conversations/%d/messages?direction=DIRECTION_BACKWARD&limit=10", m.GetConversationId()), nil, &back); status != http.StatusOK {
		t.Fatalf("backward: %d %v", status, problem)
	}
	if len(back.GetMessages()) != 3 || back.GetMessages()[0].GetSeq() != 3 || back.GetHasMore() {
		t.Fatalf("backward %v", &back)
	}

	// Strangers cannot read or write.
	err := e.call("carol", "c1", chatv1.Command_COMMAND_PULL_MESSAGES, &chatv1.PullMessagesRequest{ConversationId: m.GetConversationId()}, nil)
	if code(err) != "LARK_NOT_MEMBER" {
		t.Fatalf("stranger pull: %v", err)
	}
	if status, problem := e.api("carol", http.MethodGet, fmt.Sprintf("/v1/conversations/%d", m.GetConversationId()), nil, nil); status != http.StatusForbidden || problem == nil {
		t.Fatalf("stranger get: %d %v", status, problem)
	}
	if status, _ := e.api("", http.MethodGet, "/v1/conversations", nil, nil); status != http.StatusUnauthorized {
		t.Fatalf("anonymous list: %d", status)
	}

	// Validation errors keep their codes on both transports.
	err = e.call("alice", "a1", chatv1.Command_COMMAND_SEND_MESSAGE, &chatv1.SendMessageRequest{ConversationId: m.GetConversationId(), Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "x"}, nil)
	if code(err) != "LARK_INVALID_ARGUMENT" {
		t.Fatalf("no client ID: %v", err)
	}
	if status, problem := e.api("alice", http.MethodPost, fmt.Sprintf("/v1/conversations/%d/messages", m.GetConversationId()), &chatv1.SendMessageRequest{ClientMsgId: "big", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: strings.Repeat("a", 20000)}, nil); status != http.StatusBadRequest {
		t.Fatalf("too large: %d %v", status, problem)
	}
}

func TestSequenceUnderConcurrency(t *testing.T) {
	t.Parallel()
	e := start(t, settings{})
	users := []string{"u1", "u2", "u3", "u4"}
	g := e.group("u1", users[1:]...)
	const perUser = 15
	var wg sync.WaitGroup
	seqs := make(chan int64, len(users)*perUser)
	for _, u := range users {
		wg.Go(func() {
			for i := range perUser {
				seqs <- e.send(u, "s-"+u, g.GetConversationId(), fmt.Sprintf("%s-%d", u, i), "hello").GetSeq()
			}
		})
	}
	wg.Wait()
	close(seqs)
	var got []int64
	for s := range seqs {
		got = append(got, s)
	}
	slices.Sort(got)
	// Seq 1 is the group's creation.
	for i, s := range got {
		if s != int64(i+2) {
			t.Fatalf("seqs %v are not 2 to %d without gaps or repeats", got, len(got)+1)
		}
	}
	var page chatv1.PullMessagesResponse
	e.must("u2", "s-u2", chatv1.Command_COMMAND_PULL_MESSAGES, &chatv1.PullMessagesRequest{ConversationId: g.GetConversationId(), FromSeq: 1, Limit: 200}, &page)
	if len(page.GetMessages()) != len(got)+1 {
		t.Fatalf("pulled %d messages", len(page.GetMessages()))
	}
	var lastID int64
	for i, m := range page.GetMessages() {
		if m.GetSeq() != int64(i+1) {
			t.Fatalf("message %d has seq %d", i, m.GetSeq())
		}
		if m.GetMessageId() <= lastID {
			t.Errorf("message IDs not increasing: %d after %d", m.GetMessageId(), lastID)
		}
		lastID = m.GetMessageId()
	}
}

func TestRecallAndEdit(t *testing.T) {
	t.Parallel()
	e := start(t, settings{})
	bob := e.connect("bob", "b1")
	g := e.group("alice", "bob")
	m := e.send("alice", "a1", g.GetConversationId(), "m1", "draft")
	bob.message(m.GetSeq())

	var edited chatv1.EditMessageResponse
	e.must("alice", "a1", chatv1.Command_COMMAND_EDIT_MESSAGE, &chatv1.EditMessageRequest{ConversationId: g.GetConversationId(), Seq: m.GetSeq(), Text: "final"}, &edited)
	if edited.GetEvent().GetKind() != chatv1.MessageKind_MESSAGE_KIND_EDIT || edited.GetEvent().GetTargetSeq() != m.GetSeq() || edited.GetEvent().GetText() != "final" {
		t.Fatalf("edit event %v", &edited)
	}
	ev := bob.message(edited.GetEvent().GetSeq())
	if ev.GetMessage().GetKind() != chatv1.MessageKind_MESSAGE_KIND_EDIT {
		t.Fatalf("bob got %v", ev)
	}
	// Only the sender edits, and only texts.
	if err := e.call("bob", "b1", chatv1.Command_COMMAND_EDIT_MESSAGE, &chatv1.EditMessageRequest{ConversationId: g.GetConversationId(), Seq: m.GetSeq(), Text: "mine"}, nil); code(err) != "LARK_FORBIDDEN" {
		t.Fatalf("bob edits: %v", err)
	}
	if err := e.call("alice", "a1", chatv1.Command_COMMAND_EDIT_MESSAGE, &chatv1.EditMessageRequest{ConversationId: g.GetConversationId(), Seq: 1, Text: "x"}, nil); code(err) != "LARK_NOT_EDITABLE" {
		t.Fatalf("edit a system message: %v", err)
	}

	// The group's owner recalls bob's message, as a moderator.
	bm := e.send("bob", "b1", g.GetConversationId(), "b-1", "oops")
	var recalled chatv1.RecallMessageResponse
	if status, problem := e.api("alice", http.MethodPost, fmt.Sprintf("/v1/conversations/%d/messages/%d:recall", g.GetConversationId(), bm.GetSeq()), &chatv1.RecallMessageRequest{}, &recalled); status != http.StatusOK {
		t.Fatalf("recall: %d %v", status, problem)
	}
	if recalled.GetEvent().GetKind() != chatv1.MessageKind_MESSAGE_KIND_RECALL || recalled.GetEvent().GetTargetSeq() != bm.GetSeq() {
		t.Fatalf("recall event %v", &recalled)
	}
	if err := e.call("alice", "a1", chatv1.Command_COMMAND_RECALL_MESSAGE, &chatv1.RecallMessageRequest{ConversationId: g.GetConversationId(), Seq: bm.GetSeq()}, nil); code(err) != "LARK_NOT_RECALLABLE" {
		t.Fatalf("recall twice: %v", err)
	}
	// bob, a plain member, may not recall alice's.
	if err := e.call("bob", "b1", chatv1.Command_COMMAND_RECALL_MESSAGE, &chatv1.RecallMessageRequest{ConversationId: g.GetConversationId(), Seq: m.GetSeq()}, nil); code(err) != "LARK_FORBIDDEN" {
		t.Fatalf("bob recalls alice's: %v", err)
	}
	if err := e.call("bob", "b1", chatv1.Command_COMMAND_RECALL_MESSAGE, &chatv1.RecallMessageRequest{ConversationId: g.GetConversationId(), Seq: 999}, nil); code(err) != "LARK_MESSAGE_NOT_FOUND" {
		t.Fatalf("recall a missing message: %v", err)
	}

	// History shows the results on the messages themselves.
	var page chatv1.PullMessagesResponse
	e.must("bob", "b1", chatv1.Command_COMMAND_PULL_MESSAGES, &chatv1.PullMessagesRequest{ConversationId: g.GetConversationId(), FromSeq: 1}, &page)
	byseq := map[int64]*chatv1.Message{}
	for _, m := range page.GetMessages() {
		byseq[m.GetSeq()] = m
	}
	if got := byseq[m.GetSeq()]; got.GetText() != "final" || got.GetEditTime() == nil {
		t.Errorf("edited message %v", got)
	}
	if got := byseq[bm.GetSeq()]; !got.GetRecalled() || got.GetText() != "" {
		t.Errorf("recalled message %v", got)
	}
}

func TestFilterMasksWords(t *testing.T) {
	t.Parallel()
	e := start(t, settings{})
	g := e.group("alice", "bob")
	m := e.send("alice", "a1", g.GetConversationId(), "m1", "oh heck, Heck!")
	if m.GetText() != "oh ****, ****!" {
		t.Fatalf("masked text %q", m.GetText())
	}
}

func TestFilterRejects(t *testing.T) {
	t.Parallel()
	e := start(t, settings{filterMode: "reject"})
	g := e.group("alice", "bob")
	err := e.call("alice", "a1", chatv1.Command_COMMAND_SEND_MESSAGE, &chatv1.SendMessageRequest{
		ConversationId: g.GetConversationId(), ClientMsgId: "m1", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "darn it",
	}, nil)
	if code(err) != "LARK_CONTENT_REJECTED" {
		t.Fatalf("rejected: %v", err)
	}
	e.send("alice", "a1", g.GetConversationId(), "m2", "fine")
}

func TestSendRateLimit(t *testing.T) {
	t.Parallel()
	e := start(t, settings{sendRate: 3})
	g := e.group("alice", "bob")
	var limited bool
	for i := range 6 {
		err := e.call("alice", "a1", chatv1.Command_COMMAND_SEND_MESSAGE, &chatv1.SendMessageRequest{
			ConversationId: g.GetConversationId(), ClientMsgId: fmt.Sprint(i), Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "spam",
		}, nil)
		if code(err) == "LARK_RATE_LIMITED" {
			limited = true
			break
		} else if err != nil {
			t.Fatal(err)
		}
	}
	if !limited {
		t.Fatal("never limited")
	}
}
