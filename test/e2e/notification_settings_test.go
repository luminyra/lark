//go:build integration

package e2e

import (
	"net/http"
	"testing"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"google.golang.org/protobuf/proto"
)

// A user's settings decide what their notifications are like, over HTTP as over
// pier, and go with the user.
func TestNotificationSettings(t *testing.T) {
	t.Parallel()
	e := start(t, settings{})
	const path = "/v1/notificationSettings"
	read := func() *chatv1.NotificationSettings {
		t.Helper()
		var web, pier chatv1.NotificationSettings
		if status, problem := e.api("bob", http.MethodGet, path, nil, &web); status != http.StatusOK {
			t.Fatalf("over HTTP: %d %v", status, problem)
		}
		e.must("bob", "b1", chatv1.Command_COMMAND_GET_NOTIFICATION_SETTINGS, &chatv1.GetNotificationSettingsRequest{}, &pier)
		if !proto.Equal(&web, &pier) {
			t.Errorf("over HTTP %v, over pier %v", &web, &pier)
		}
		return &web
	}
	defaults := &chatv1.NotificationSettings{
		Level: chatv1.NotificationLevel_NOTIFICATION_LEVEL_ALL, Preview: chatv1.NotificationPreview_NOTIFICATION_PREVIEW_FULL,
	}
	if s := read(); !proto.Equal(s, defaults) {
		t.Errorf("at first: %v", s)
	}

	want := &chatv1.NotificationSettings{
		Level: chatv1.NotificationLevel_NOTIFICATION_LEVEL_MENTIONS, Preview: chatv1.NotificationPreview_NOTIFICATION_PREVIEW_SENDER,
		Silent: true, MuteMachines: true, Language: "zh-Hans",
	}
	var saved chatv1.NotificationSettings
	if status, problem := e.api("bob", http.MethodPut, path, want, &saved); status != http.StatusOK || !proto.Equal(&saved, want) {
		t.Fatalf("saved %v: %d %v", &saved, status, problem)
	}
	if s := read(); !proto.Equal(s, want) {
		t.Errorf("once saved: %v", s)
	}
	for _, bad := range []*chatv1.NotificationSettings{{Level: 4}, {Preview: 256}, {Language: "zh_CN"}} {
		if status, _ := e.api("bob", http.MethodPut, path, bad, nil); status != http.StatusBadRequest {
			t.Errorf("%v: %d", bad, status)
		}
	}

	// The group's message passes bob by, and the one to him alone does not.
	e.ward.setTargets("bob", target("b1", "fcm", "tok-b1", ""))
	if status := e.webhook("user.updated", map[string]any{"user": map[string]any{"userId": "alice", "displayName": "Alice"}}); status != http.StatusNoContent {
		t.Fatalf("webhook: %d", status)
	}
	e.send("alice", "a1", e.group("alice", "bob", "carol").GetConversationId(), "m1", "secret")
	e.must("alice", "a1", chatv1.Command_COMMAND_SEND_MESSAGE, &chatv1.SendMessageRequest{
		PeerId: "bob", ClientMsgId: "m2", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "secret",
	}, &chatv1.SendMessageResponse{})
	if n := e.push.next(t).Notification; n.Title != "Alice" || n.Body != "发来一条消息" || n.Sound != "" {
		t.Errorf("notification %+v", n)
	}

	// An update replaces all of them: what it leaves out is the default again.
	e.must("bob", "b1", chatv1.Command_COMMAND_UPDATE_NOTIFICATION_SETTINGS, &chatv1.UpdateNotificationSettingsRequest{}, &saved)
	if s := read(); !proto.Equal(s, defaults) || !proto.Equal(&saved, defaults) {
		t.Errorf("once reset: %v, answered %v", s, &saved)
	}

	if status := e.webhook("user.deleted", map[string]any{"user": map[string]any{"userId": "bob"}}); status != http.StatusNoContent {
		t.Fatalf("user.deleted: %d", status)
	}
	if n := e.count("SELECT count(*) FROM notification_settings WHERE user_id = 'bob'"); n != 0 {
		t.Errorf("%d rows of a deleted user", n)
	}
	if status, _ := e.api("", http.MethodGet, path, nil, nil); status != http.StatusUnauthorized {
		t.Errorf("without a token: %d", status)
	}
}
