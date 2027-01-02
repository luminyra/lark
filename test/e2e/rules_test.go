//go:build integration

package e2e

import (
	"net/http"
	"testing"

	adminv1 "github.com/luminyra/lark/api/gen/go/lark/admin/v1"
	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"google.golang.org/protobuf/proto"
)

// Users read the rules of their app as they are now, and nobody else does.
func TestGetRules(t *testing.T) {
	t.Parallel()
	d := openDesk(t, settings{extra: "\n[uploads.image]\nmax_size = 1000\n"})
	read := func() *chatv1.Rules {
		t.Helper()
		var web, pier chatv1.Rules
		if status, problem := d.api("alice", http.MethodGet, "/v1/rules", nil, &web); status != http.StatusOK {
			t.Fatalf("over HTTP: %d %v", status, problem)
		}
		d.must("alice", "a1", chatv1.Command_COMMAND_GET_RULES, &chatv1.GetRulesRequest{}, &pier)
		if !proto.Equal(&web, &pier) {
			t.Errorf("over HTTP %v, over pier %v", &web, &pier)
		}
		return &web
	}
	want := &chatv1.Rules{
		EditWindowSeconds: 3600, RecallWindowSeconds: 3600, ModeratorsRecall: true, MembersCanAdd: true, MaxGroupMembers: 6,
		MaxTextBytes: 16 << 10, MaxMentions: 50,
		MaxImageBytes: 1000, MaxFileBytes: 100 << 20, MaxAudioBytes: 20 << 20, MaxVideoBytes: 200 << 20,
	}
	if r := read(); !proto.Equal(r, want) {
		t.Errorf("at first: %v, want %v", r, want)
	}

	got[*adminv1.AppSettings](t)(d.update(appID, func(r *adminv1.UpdateAppRequest) {
		r.Rules.EditWindowSeconds, r.Rules.RecallWindowSeconds, r.Rules.ModeratorsRecall = 0, 60, false
		r.Rules.MembersCanMentionAll, r.Rules.StrictMentions, r.Rules.MaxGroupMembers = true, true, 9
		r.Rules.GroupAdditions = adminv1.GroupAdditions_GROUP_ADDITIONS_BACKEND
		r.Rules.Limits = &adminv1.UserLimits{MaxMentions: proto.Int32(7)}
	}))
	want.EditWindowSeconds, want.RecallWindowSeconds, want.ModeratorsRecall = 0, 60, false
	want.MembersCanMentionAll, want.StrictMentions, want.MaxGroupMembers = true, true, 9
	want.MembersCanAdd, want.MaxMentions = false, 7
	if r := read(); !proto.Equal(r, want) {
		t.Errorf("once changed: %v, want %v", r, want)
	}

	if status, _ := d.api("", http.MethodGet, "/v1/rules", nil, nil); status != http.StatusUnauthorized {
		t.Errorf("without a token: %d", status)
	}
}
