//go:build integration

package e2e

import (
	"maps"
	"net/http"
	"slices"
	"sync"
	"testing"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/lark/event"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// TestCreateGroupOnceOverEveryTransport retries one creation over pier,
// HTTP and gRPC at once.
func TestCreateGroupOnceOverEveryTransport(t *testing.T) {
	t.Parallel()
	e := start(t, settings{})
	req := &chatv1.CreateGroupRequest{Name: "Team", MemberIds: []string{"bob"}, ClientGroupId: "g-1"}
	chat, ctx := e.chat(), metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+e.ward.token("alice", "g1"))
	var mu sync.Mutex
	var wg sync.WaitGroup
	groups := map[int64]int{}
	for range 4 {
		for _, create := range []func(*chatv1.Conversation) error{
			func(c *chatv1.Conversation) error {
				return e.call("alice", "a1", chatv1.Command_COMMAND_CREATE_GROUP, req, c)
			},
			func(c *chatv1.Conversation) error {
				if status, problem := e.api("alice", http.MethodPost, "/v1/conversations:group", req, c); status != http.StatusOK {
					t.Errorf("http: %d %v", status, problem)
				}
				return nil
			},
			func(c *chatv1.Conversation) error {
				got, err := chat.CreateGroup(ctx, req)
				if err == nil {
					proto.Merge(c, got)
				}
				return err
			},
		} {
			wg.Go(func() {
				var c chatv1.Conversation
				if err := create(&c); err != nil {
					t.Error(err)
				}
				mu.Lock()
				defer mu.Unlock()
				groups[c.GetConversationId()]++
			})
		}
	}
	wg.Wait()
	if len(groups) != 1 {
		t.Fatalf("groups %v", groups)
	}
	var list chatv1.ListConversationsResponse
	e.must("bob", "b1", chatv1.Command_COMMAND_LIST_CONVERSATIONS, &chatv1.ListConversationsRequest{}, &list)
	if len(list.GetConversations()) != 1 {
		t.Fatalf("bob lists %v", &list)
	}
	id := list.GetConversations()[0].GetConversationId()
	e.must("alice", "a1", chatv1.Command_COMMAND_DISBAND_GROUP, &chatv1.DisbandGroupRequest{ConversationId: id}, nil)
	if err := e.call("alice", "a1", chatv1.Command_COMMAND_CREATE_GROUP, req, nil); code(err) != "LARK_GROUP_DISBANDED" {
		t.Errorf("disbanded: %v", err)
	}
	if status, problem := e.api("alice", http.MethodPost, "/v1/conversations:group", req, nil); status != http.StatusBadRequest || reason(problem) != "LARK_GROUP_DISBANDED" {
		t.Errorf("disbanded over http: %d %v", status, problem)
	}
}

// TestBackendCreatesGroups makes a group with its attributes with the admin
// key, and checks what the members and another backend see of it.
func TestBackendCreatesGroups(t *testing.T) {
	t.Parallel()
	e := start(t, settings{app: `group_additions = "admin"`, extra: "\n[events]\nenabled = true\ninterval = \"100ms\"\n"})
	bob := e.connect("bob", "b1")
	admin, ctx := e.admin(appID, "")
	attributes := map[string]string{"ticket": "42"}
	req := &chatv1.AdminServiceCreateGroupRequest{OwnerId: "alice", Name: "Ticket 42", MemberIds: []string{"bob"}, Attributes: attributes, ClientGroupId: "ticket-42"}
	made, err := admin.CreateGroup(ctx, req)
	if err != nil || made.GetDuplicate() || made.GetConversation().GetOwnerId() != "alice" || made.GetConversation().GetMembership() != nil || !maps.Equal(made.GetConversation().GetAttributes(), attributes) {
		t.Fatalf("made %v, %v", made, err)
	}
	id := made.GetConversation().GetConversationId()
	if s := bob.message(1).GetMessage().GetSystem(); s.GetType() != chatv1.SystemEventType_SYSTEM_EVENT_TYPE_CREATED || !maps.Equal(s.GetAttributes(), attributes) {
		t.Errorf("bob is pushed %v", s)
	}
	if again, err := admin.CreateGroup(ctx, req); err != nil || !again.GetDuplicate() || again.GetConversation().GetConversationId() != id {
		t.Errorf("again %v, %v", again, err)
	}
	var found chatv1.ListConversationsResponse
	if status, _ := e.api("alice", http.MethodGet, "/v1/conversations?attribute_key=ticket&attribute_value=42", nil, &found); status != http.StatusOK || len(found.GetConversations()) != 1 {
		t.Errorf("alice finds %d %v", status, &found)
	}
	heard := e.backend("groups").wait(1)
	if c := heard[0].conv; heard[0].t != event.ConversationCreated || c.ActorID != "alice" || !slices.Equal(c.MemberIDs, []string{"alice", "bob"}) || !maps.Equal(c.Attributes, attributes) {
		t.Errorf("heard %+v", heard[0])
	}

	// The other app's key makes its own, and a user's token none.
	other, octx := e.admin("app-2", "")
	if theirs, err := other.CreateGroup(octx, req); err != nil || theirs.GetDuplicate() || theirs.GetConversation().GetConversationId() == id {
		t.Errorf("app-2 made %v, %v", theirs, err)
	}
	user, uctx := e.admin("", "Bearer "+e.ward.token("alice", "a1"))
	if _, err := user.CreateGroup(uctx, req); status.Code(err) != codes.PermissionDenied {
		t.Errorf("a user: %v", err)
	}
	if _, err := admin.CreateGroup(ctx, &chatv1.AdminServiceCreateGroupRequest{OwnerId: "alice", Name: "x", Attributes: map[string]string{"a b": "c"}}); status.Code(err) != codes.InvalidArgument {
		t.Errorf("a bad attribute: %v", err)
	}
}
