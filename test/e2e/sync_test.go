//go:build integration

package e2e

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
)

func TestSync(t *testing.T) {
	t.Parallel()
	e := start(t, settings{})

	// A new device starts from the present.
	var boot chatv1.SyncResponse
	e.must("bob", "b1", chatv1.Command_COMMAND_SYNC, &chatv1.SyncRequest{}, &boot)
	if boot.GetCursor() == "" || len(boot.GetChanges()) != 0 || len(boot.GetConversations()) != 0 || boot.GetHasMore() {
		t.Fatalf("bootstrap %v", &boot)
	}

	g := e.group("alice", "bob")
	e.send("alice", "a1", g.GetConversationId(), "m1", "hello")
	var direct chatv1.SendMessageResponse
	e.must("carol", "c1", chatv1.Command_COMMAND_SEND_MESSAGE, &chatv1.SendMessageRequest{PeerId: "bob", ClientMsgId: "c", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "yo"}, &direct)

	// The change log says bob joined the group and the direct
	// conversation; the activity says how far each goes.
	var first chatv1.SyncResponse
	e.must("bob", "b2", chatv1.Command_COMMAND_SYNC, &chatv1.SyncRequest{Cursor: boot.GetCursor()}, &first)
	if len(first.GetChanges()) != 2 || first.GetChanges()[0].GetType() != chatv1.ChangeType_CHANGE_TYPE_JOINED ||
		first.GetChanges()[0].GetConversation().GetConversationId() != g.GetConversationId() || first.GetHasMore() {
		t.Fatalf("first sync %v", &first)
	}
	maxSeq := map[int64]int64{}
	for _, c := range first.GetConversations() {
		maxSeq[c.GetConversationId()] = c.GetMaxSeq()
	}
	if maxSeq[g.GetConversationId()] != 2 || maxSeq[direct.GetMessage().GetConversationId()] != 1 {
		t.Fatalf("activity %v", first.GetConversations())
	}

	// Reading on one device is a change for the others.
	e.must("bob", "b1", chatv1.Command_COMMAND_MARK_READ, &chatv1.MarkReadRequest{ConversationId: g.GetConversationId(), Seq: 2}, &chatv1.MarkReadResponse{})
	var second chatv1.SyncResponse
	if status, problem := e.api("bob", http.MethodPost, "/v1/sync", &chatv1.SyncRequest{Cursor: first.GetCursor()}, &second); status != http.StatusOK {
		t.Fatalf("sync over HTTP: %d %v", status, problem)
	}
	if len(second.GetChanges()) != 1 || second.GetChanges()[0].GetType() != chatv1.ChangeType_CHANGE_TYPE_READ || second.GetChanges()[0].GetReadSeq() != 2 {
		t.Fatalf("second sync %v", &second)
	}

	// Pages: one change at a time.
	page := &chatv1.SyncResponse{}
	e.must("bob", "b3", chatv1.Command_COMMAND_SYNC, &chatv1.SyncRequest{Cursor: boot.GetCursor(), Limit: 1}, page)
	if len(page.GetChanges()) != 1 || !page.GetHasMore() {
		t.Fatalf("first page %v", page)
	}
	seen := len(page.GetChanges())
	for page.GetHasMore() {
		next := &chatv1.SyncResponse{}
		e.must("bob", "b3", chatv1.Command_COMMAND_SYNC, &chatv1.SyncRequest{Cursor: page.GetCursor(), Limit: 1}, next)
		seen += len(next.GetChanges())
		page = next
	}
	if seen != 3 {
		t.Fatalf("paged %d changes", seen)
	}

	// A cursor lark did not make.
	err := e.call("bob", "b1", chatv1.Command_COMMAND_SYNC, &chatv1.SyncRequest{Cursor: "nonsense"}, nil)
	if code(err) != "LARK_INVALID_CURSOR" {
		t.Fatalf("bad cursor: %v", err)
	}
}

func TestUploads(t *testing.T) {
	t.Parallel()
	e := start(t, settings{})
	g := e.group("alice", "bob")
	id := g.GetConversationId()

	var put chatv1.CreateUploadResponse
	if status, problem := e.api("bob", http.MethodPost, fmt.Sprintf("/v1/conversations/%d/uploads", id), &chatv1.CreateUploadRequest{
		Kind: chatv1.MessageKind_MESSAGE_KIND_IMAGE, ContentType: "image/png", Size: 2048,
	}, &put); status != http.StatusOK {
		t.Fatalf("upload: %d %v", status, problem)
	}
	prefix := fmt.Sprintf("%s/%d/", appID, id)
	if !strings.HasPrefix(put.GetKey(), prefix) || put.GetMethod() != http.MethodPut || !strings.HasPrefix(put.GetUrl(), e.bucket.URL+"/lark/pending%20uploads/"+prefix) || put.GetExpireTime() == nil {
		t.Fatalf("put %v", &put)
	}
	var post chatv1.CreateUploadResponse
	e.api("bob", http.MethodPost, fmt.Sprintf("/v1/conversations/%d/uploads", id), &chatv1.CreateUploadRequest{
		Kind: chatv1.MessageKind_MESSAGE_KIND_FILE, ContentType: "application/pdf", Size: 4096, Method: chatv1.UploadMethod_UPLOAD_METHOD_POST,
	}, &post)
	if post.GetMethod() != http.MethodPost || post.GetFields()["key"] != "pending uploads/"+post.GetKey() {
		t.Fatalf("post %v", &post)
	}
	if status, problem := e.api("bob", http.MethodPost, fmt.Sprintf("/v1/conversations/%d/uploads", id), &chatv1.CreateUploadRequest{
		Kind: chatv1.MessageKind_MESSAGE_KIND_IMAGE, ContentType: "application/x-msdownload", Size: 10,
	}, nil); status != http.StatusBadRequest || reason(problem) != "LARK_UPLOAD_REFUSED" {
		t.Fatalf("wrong type: %d %v", status, problem)
	}
	if status, _ := e.api("carol", http.MethodPost, fmt.Sprintf("/v1/conversations/%d/uploads", id), &chatv1.CreateUploadRequest{
		Kind: chatv1.MessageKind_MESSAGE_KIND_IMAGE, ContentType: "image/png", Size: 10,
	}, nil); status != http.StatusForbidden {
		t.Fatalf("stranger uploads: %d", status)
	}

	// The uploaded file goes into a message, once it is there.
	var sent chatv1.SendMessageResponse
	image := &chatv1.SendMessageRequest{
		ConversationId: id, ClientMsgId: "img", Kind: chatv1.MessageKind_MESSAGE_KIND_IMAGE,
		Attachment: &chatv1.Attachment{Key: put.GetKey(), ContentType: "image/png", Size: 2048, Width: 10, Height: 10, Caption: "look"},
	}
	if err := e.call("bob", "b1", chatv1.Command_COMMAND_SEND_MESSAGE, image, nil); code(err) != "LARK_INVALID_ARGUMENT" {
		t.Fatalf("a file that nobody uploaded: %v", err)
	}
	e.upload(&put, "image/png", "picture")
	e.must("bob", "b1", chatv1.Command_COMMAND_SEND_MESSAGE, image, &sent)
	// The address still works, but no longer for what the members see.
	e.upload(&put, "text/html", "another")
	if sent.GetMessage().GetAttachment().GetKey() != put.GetKey() {
		t.Fatalf("image message %v", &sent)
	}
	err := e.call("bob", "b1", chatv1.Command_COMMAND_SEND_MESSAGE, &chatv1.SendMessageRequest{
		ConversationId: id, ClientMsgId: "img2", Kind: chatv1.MessageKind_MESSAGE_KIND_IMAGE, Attachment: &chatv1.Attachment{Key: "app-1/1/other"},
	}, nil)
	if code(err) != "LARK_INVALID_ARGUMENT" {
		t.Fatalf("foreign attachment: %v", err)
	}

	// Members download; others do not, nor keys of other conversations.
	var down chatv1.GetDownloadURLResponse
	if status, problem := e.api("alice", http.MethodGet, fmt.Sprintf("/v1/conversations/%d/downloads?key=%s", id, url.QueryEscape(put.GetKey())), nil, &down); status != http.StatusOK {
		t.Fatalf("download: %d %v", status, problem)
	}
	if !strings.Contains(down.GetUrl(), "X-Amz-Signature=") {
		t.Fatalf("download %v", &down)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, down.GetUrl(), nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil || string(body) != "picture" || resp.Header.Get("Content-Type") != "image/png" || resp.Header.Get("Content-Disposition") != "inline" {
		t.Fatalf("downloaded %q as %v, %v", body, resp.Header, err)
	}
	if status, _ := e.api("alice", http.MethodGet, fmt.Sprintf("/v1/conversations/%d/downloads?key=%s", id, url.QueryEscape("app-1/1/x")), nil, nil); status != http.StatusBadRequest {
		t.Fatalf("foreign download: %d", status)
	}

	// A group's picture is uploaded before the group exists.
	var avatar chatv1.CreateUploadResponse
	if status, problem := e.api("alice", http.MethodPost, "/v1/conversations/0/uploads", &chatv1.CreateUploadRequest{
		Kind: chatv1.MessageKind_MESSAGE_KIND_IMAGE, ContentType: "image/jpeg", Size: 100,
	}, &avatar); status != http.StatusOK {
		t.Fatalf("avatar upload: %d %v", status, problem)
	}
	e.upload(&avatar, "image/jpeg", "face")
	var withAvatar chatv1.Conversation
	if status, problem := e.api("alice", http.MethodPost, "/v1/conversations:group", &chatv1.CreateGroupRequest{Name: "Pics", AvatarKey: avatar.GetKey(), MemberIds: []string{"bob"}}, &withAvatar); status != http.StatusOK {
		t.Fatalf("group with avatar: %d %v", status, problem)
	}
	if status, problem := e.api("bob", http.MethodGet, fmt.Sprintf("/v1/conversations/%d/downloads?key=%s", withAvatar.GetConversationId(), url.QueryEscape(avatar.GetKey())), nil, &down); status != http.StatusOK {
		t.Fatalf("avatar download: %d %v", status, problem)
	}
}
