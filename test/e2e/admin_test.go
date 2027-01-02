//go:build integration

package e2e

import (
	"net/http"
	"strings"
	"testing"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/seal/pass"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// grpcReason returns the LARK_ reason of a gRPC error.
func grpcReason(err error) string {
	for _, d := range status.Convert(err).Details() {
		if info, ok := d.(*errdetails.ErrorInfo); ok {
			return info.GetReason()
		}
	}
	return ""
}

// TestAdminDecidesDirectAccess revokes a pair's access with app-1's admin
// key and checks that every transport refuses the pair the same way, and
// that app-2 sees none of it.
func TestAdminDecidesDirectAccess(t *testing.T) {
	t.Parallel()
	e := start(t, settings{})
	var direct chatv1.Conversation
	e.must("alice", "a1", chatv1.Command_COMMAND_CREATE_DIRECT_CONVERSATION, &chatv1.CreateDirectConversationRequest{PeerId: "bob"}, &direct)
	e.send("alice", "a1", direct.GetConversationId(), "m1", "hello")

	admin, ctx := e.admin(appID, "")
	resp, err := admin.SetDirectAccess(ctx, &chatv1.SetDirectAccessRequest{
		UserId: "bob", PeerId: "alice", Decision: chatv1.DirectAccessDecision_DIRECT_ACCESS_DECISION_DENY, Revision: 3,
	})
	if err != nil || !resp.GetApplied() || resp.GetAccess().GetAllowed() || resp.GetAccess().GetRevision() != 3 {
		t.Fatalf("deny: %v, %v", resp, err)
	}
	late, err := admin.SetDirectAccess(ctx, &chatv1.SetDirectAccessRequest{
		UserId: "alice", PeerId: "bob", Decision: chatv1.DirectAccessDecision_DIRECT_ACCESS_DECISION_ALLOW, Revision: 2,
	})
	if err != nil || late.GetApplied() || late.GetAccess().GetAllowed() {
		t.Fatalf("late allowance: %v, %v", late, err)
	}
	_, err = admin.SetDirectAccess(ctx, &chatv1.SetDirectAccessRequest{
		UserId: "alice", PeerId: "bob", Decision: chatv1.DirectAccessDecision_DIRECT_ACCESS_DECISION_ALLOW, Revision: 3,
	})
	if status.Code(err) != codes.Aborted || grpcReason(err) != "LARK_ACCESS_CONFLICT" {
		t.Fatalf("conflict: %v", err)
	}
	if _, err := admin.SetDirectAccess(ctx, &chatv1.SetDirectAccessRequest{UserId: "alice", PeerId: "bob", Revision: 4}); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("no decision: %v", err)
	}
	got, err := admin.GetDirectAccess(ctx, &chatv1.GetDirectAccessRequest{UserId: "alice", PeerId: "bob"})
	if err != nil || got.GetDecision() != chatv1.DirectAccessDecision_DIRECT_ACCESS_DECISION_DENY || got.GetUpdateTime() == nil {
		t.Fatalf("read back: %v, %v", got, err)
	}

	// The socket, HTTP and gRPC refuse the pair alike.
	id := direct.GetConversationId()
	send := &chatv1.SendMessageRequest{ConversationId: id, ClientMsgId: "m2", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "x"}
	if err := e.call("bob", "b1", chatv1.Command_COMMAND_SEND_MESSAGE, send, nil); code(err) != "LARK_CONTACT_DENIED" {
		t.Fatalf("socket: %v", err)
	}
	if err := e.call("bob", "b1", chatv1.Command_COMMAND_TYPING, &chatv1.TypingRequest{ConversationId: id, Typing: true}, nil); code(err) != "LARK_CONTACT_DENIED" {
		t.Fatalf("socket typing: %v", err)
	}
	status403, problem := e.api("bob", http.MethodPost, "/v1/messages", &chatv1.SendMessageRequest{PeerId: "alice", ClientMsgId: "m3", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "x"}, nil)
	if status403 != http.StatusForbidden || reason(problem) != "LARK_CONTACT_DENIED" {
		t.Fatalf("http: %d %v", status403, problem)
	}
	chat := e.chat()
	_, err = chat.SendMessage(metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+e.ward.token("alice", "g1")), send)
	if status.Code(err) != codes.PermissionDenied || grpcReason(err) != "LARK_CONTACT_DENIED" {
		t.Fatalf("grpc: %v", err)
	}
	// History stays readable.
	var pulled chatv1.PullMessagesResponse
	e.must("bob", "b1", chatv1.Command_COMMAND_PULL_MESSAGES, &chatv1.PullMessagesRequest{ConversationId: id}, &pulled)
	if len(pulled.GetMessages()) != 1 {
		t.Fatalf("history %v", &pulled)
	}

	// app-2's key acts in app-2 alone.
	other, octx := e.admin("app-2", "")
	theirs, err := other.GetDirectAccess(octx, &chatv1.GetDirectAccessRequest{UserId: "alice", PeerId: "bob"})
	if err != nil || theirs.GetDecision() != chatv1.DirectAccessDecision_DIRECT_ACCESS_DECISION_UNSPECIFIED || !theirs.GetAllowed() ||
		theirs.GetMode() != chatv1.DirectAccessMode_DIRECT_ACCESS_MODE_OPEN {
		t.Fatalf("app-2 sees %v, %v", theirs, err)
	}
}

// TestAdminServiceRefusesOthers checks that only admin keys reach
// AdminService, and that admin keys reach nothing else.
func TestAdminServiceRefusesOthers(t *testing.T) {
	t.Parallel()
	e := start(t, settings{})
	req := &chatv1.GetDirectAccessRequest{UserId: "alice", PeerId: "bob"}
	forged := "lark_AAAAAAAAAAAA_" + strings.Repeat("a", 38)
	for name, authorization := range map[string]string{
		"nothing":       "",
		"a user token":  "Bearer " + e.ward.token("alice", "a1"),
		"a forged key":  "Bearer " + forged,
		"a basic login": "Basic YWxpY2U6cGFzcw==",
	} {
		admin, ctx := e.admin("", authorization)
		if _, err := admin.GetDirectAccess(ctx, req); status.Code(err) != codes.Unauthenticated && status.Code(err) != codes.PermissionDenied {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A gateway's signed identity is a user's, not an admin's.
	admin, ctx := e.admin("", "")
	md := metadata.MD{}
	if err := e.gateway.Write(mdCarrier(md), pass.Identity{Issuer: issuer, Subject: "alice", App: appID, AuthMethod: "service", Scopes: []string{"lark.admin"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.GetDirectAccess(metadata.NewOutgoingContext(ctx, md), req); status.Code(err) != codes.PermissionDenied || grpcReason(err) != "LARK_NOT_ADMIN" {
		t.Errorf("signed identity: %v", err)
	}
	// An admin key is no user: the chat methods refuse it, over gRPC and
	// HTTP.
	chat := e.chat()
	key := "Bearer " + e.adminKeys[appID]
	_, err := chat.ListConversations(metadata.AppendToOutgoingContext(t.Context(), "authorization", key), &chatv1.ListConversationsRequest{})
	if status.Code(err) != codes.PermissionDenied || grpcReason(err) != "LARK_NOT_A_USER" {
		t.Errorf("admin key on ChatService: %v", err)
	}
	r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+e.addrs["http"].String()+"/v1/conversations", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Authorization", key)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("admin key over HTTP: %d", resp.StatusCode)
	}
}

// chat returns ChatService over gRPC.
func (e *env) chat() chatv1.ChatServiceClient {
	e.t.Helper()
	conn, err := grpc.NewClient(e.addrs["grpc"].String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = conn.Close() })
	return chatv1.NewChatServiceClient(conn)
}

// mdCarrier writes signed identity headers into gRPC metadata.
type mdCarrier metadata.MD

func (m mdCarrier) Get(name string) string { return strings.Join(metadata.MD(m).Get(name), "\n") }
func (m mdCarrier) Set(name, value string) { metadata.MD(m).Set(name, value) }
func (m mdCarrier) Del(name string)        { metadata.MD(m).Delete(name) }
func (m mdCarrier) Keys() []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}
