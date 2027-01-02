//go:build integration

package e2e

import (
	"maps"
	"net/http"
	"testing"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	wardevent "github.com/luminyra/ward/event"
)

// Everything of an app goes that ward deleted, used or not, and nothing of
// another; what ward still has stays, whatever an event says of it.
func TestAppDeleted(t *testing.T) {
	t.Parallel()
	e := start(t, withConsole())
	of := func(app string) map[string]int {
		t.Helper()
		left := map[string]int{}
		var tables []string
		rows, err := e.db.QueryContext(t.Context(), "SELECT table_name FROM information_schema.columns WHERE table_schema = current_schema() AND column_name = 'app_id'")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				t.Fatal(err)
			}
			tables = append(tables, name)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		for _, name := range tables {
			if n := e.count("SELECT count(*) FROM "+name+" WHERE app_id = $1", app); n > 0 {
				left[name] = n
			}
		}
		return left
	}
	g := e.group("alice", "bob")
	var bad *chatv1.Message
	for _, text := range []string{"one", "two", "three"} {
		bad = e.send("bob", "s", g.GetConversationId(), text, text)
	}
	var reported chatv1.ReportMessagesResponse
	e.must("alice", "s", chatv1.Command_COMMAND_REPORT_MESSAGES, &chatv1.ReportMessagesRequest{ConversationId: g.GetConversationId(), Seqs: []int64{bad.GetSeq()}, Kind: "spam"}, &reported)
	e.event("user.updated", map[string]any{"userId": "bob", "user": map[string]any{"userId": "bob", "displayName": "Bob"}})
	eventually(t, "bob's name", func() bool { return of(appID)["users"] > 0 })
	e.must("alice", "s", chatv1.Command_COMMAND_UPDATE_NOTIFICATION_SETTINGS, &chatv1.UpdateNotificationSettingsRequest{}, &chatv1.NotificationSettings{})
	before, other := of(appID), of("app-2")
	if before["conversations"] != 1 || before["reports"] != 1 || before["user_changes"] == 0 || before["notification_settings"] != 1 || other["apps"] != 1 {
		t.Fatalf("before: %v, %v", before, other)
	}

	// ward still has it: an event of now is asked about again, and none deletes.
	if got := e.webhook(string(wardevent.AppDeleted), map[string]any{}); got != http.StatusInternalServerError {
		t.Errorf("an event before ward says so itself: %d", got)
	}
	if after := of(appID); !maps.Equal(before, after) {
		t.Fatalf("what ward still has: %v, of %v", after, before)
	}

	e.ward.gone.Store(true)
	e.event(string(wardevent.AppDeleted), map[string]any{})
	eventually(t, "everything of the app to go", func() bool { return len(of(appID)) == 0 })
	for _, table := range []string{"messages", "members", "report_messages"} {
		if n := e.count("SELECT count(*) FROM " + table); n != 0 {
			t.Errorf("%d rows of %s are left", n, table)
		}
	}
	if after := of("app-2"); !maps.Equal(other, after) {
		t.Errorf("another app has %v, of %v", after, other)
	}
	eventually(t, "a token of the deleted app to be refused", func() bool {
		status, _ := e.api("alice", http.MethodGet, "/v1/conversations", nil, &chatv1.ListConversationsResponse{})
		return status == http.StatusUnauthorized || status == http.StatusForbidden
	})
	if n := e.count("SELECT count(*) FROM lark_audit WHERE stream = $1 AND action = 'app.delete' AND actor_id = 'ward'", appID); n != 1 {
		t.Errorf("%d records of it", n)
	}
	if got := e.webhook(string(wardevent.AppDeleted), map[string]any{}); got != http.StatusNoContent {
		t.Errorf("told again: %d", got)
	}
}
