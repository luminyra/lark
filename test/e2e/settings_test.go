//go:build integration

package e2e

import (
	"context"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	adminv1 "github.com/luminyra/lark/api/gen/go/lark/admin/v1"
	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/lark/internal/lark"
	"github.com/luminyra/seal/safe"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const (
	invalid = "LARK_INVALID_ARGUMENT"
	changed = "LARK_SETTINGS_CHANGED"
	stopped = "LARK_APP_UNUSABLE"
	unknown = "LARK_UNKNOWN_APP"
	third   = "app-3" // which ward has, and lark does not serve at first.
)

// desk is a lark with a console, and its operators.
type desk struct {
	*env
	adminv1.AdminServiceClient
	viewer context.Context
	// setter may change the settings, and nothing else.
	setter context.Context
}

func openDesk(t *testing.T, s settings) *desk {
	t.Helper()
	console := withConsole()
	s.app, s.extra = console.app+"\n"+s.app, console.extra+s.extra
	e := start(t, s)
	return e.desk(e.addrs["grpc"].String())
}

// desk calls the replica at addr.
func (e *env) desk(addr string) *desk {
	at := *e
	at.addrs = map[string]net.Addr{"grpc": address(addr)}
	as := func(token string) context.Context {
		return metadata.AppendToOutgoingContext(e.t.Context(), "authorization", "Bearer "+token)
	}
	return &desk{e, adminv1.NewAdminServiceClient(at.dial()), as(e.operator("eve", "lark.viewer")), as(e.operator("sam", "lark.settings"))}
}

type address string

func (address) Network() string  { return "tcp" }
func (a address) String() string { return string(a) }

func got[T any](t testing.TB) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func reasonOf(err error) string {
	if err == nil {
		return ""
	}
	for _, d := range status.Convert(err).Details() {
		if info, ok := d.(*errdetails.ErrorInfo); ok && info.GetDomain() == "lark.luminyra.dev" {
			return info.GetReason()
		}
	}
	return err.Error()
}

func (e *env) expect(what string, err error, want string) {
	e.t.Helper()
	if got := reasonOf(err); got != want {
		e.t.Errorf("%s: %q, want %q", what, got, want)
	}
}

func (e *env) count(query string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.db.QueryRowContext(e.t.Context(), query, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// sql changes the database by hand, as lark never does, and has every replica
// read the settings again.
func (e *env) sql(stmt string, args ...any) {
	e.t.Helper()
	for _, x := range []struct {
		stmt string
		args []any
	}{{stmt, args}, {"UPDATE settings_revision SET revision = revision + 1", nil}} {
		if _, err := e.db.ExecContext(e.t.Context(), x.stmt, x.args...); err != nil {
			e.t.Fatal(err)
		}
	}
}

func (d *desk) app(id string) *adminv1.AppSettings {
	d.t.Helper()
	return got[*adminv1.AppSettings](d.t)(d.GetApp(d.viewer, &adminv1.GetAppRequest{AppId: id}))
}

// update saves the settings of an app as they are, but for what change does.
func (d *desk) update(id string, change func(*adminv1.UpdateAppRequest)) (*adminv1.AppSettings, error) {
	d.t.Helper()
	now := d.app(id)
	r := &adminv1.UpdateAppRequest{AppId: id, Revision: now.GetRevision(), Enabled: now.GetApp().GetEnabled(), Rules: now.GetRules()}
	change(r)
	return d.UpdateApp(d.setter, r)
}

// say sends a text over the socket, and returns the code of the refusal.
func (e *env) say(user string, conversation int64, id, text string) string {
	return code(e.call(user, "s", chatv1.Command_COMMAND_SEND_MESSAGE, &chatv1.SendMessageRequest{
		ConversationId: conversation, ClientMsgId: id, Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: text,
	}, &chatv1.SendMessageResponse{}))
}

// An app of ward is added, called at once and on another replica, changed,
// turned off and deleted, and no answer but one has its key.
func TestAppSettings(t *testing.T) {
	t.Parallel()
	d := openDesk(t, settings{})
	for id, want := range map[string]string{"": invalid, "a/b": invalid, "nobody": invalid, consoleApp: invalid, appID: "LARK_APP_EXISTS"} {
		_, err := d.CreateApp(d.setter, &adminv1.CreateAppRequest{AppId: id})
		d.expect("add "+id, err, want)
	}
	d.ward.down.Store(true)
	_, err := d.CreateApp(d.setter, &adminv1.CreateAppRequest{AppId: third})
	d.expect("add while ward is down", err, "LARK_WARD_UNAVAILABLE")
	d.ward.down.Store(false)
	added := got[*adminv1.AppSettings](t)(d.CreateApp(d.setter, &adminv1.CreateAppRequest{AppId: third}))
	if a, r := added.GetApp(), added.GetRules(); a.GetName() != "Third" || a.GetIconUrl() != "https://ward.test/app-3/128.png" || !a.GetEnabled() || a.GetReports() ||
		r.GetMaxGroupMembers() != 1000 || r.GetRecallWindowSeconds() != 120 || !r.GetDirectReadReceipts() || r.GetGroupAdditions() != adminv1.GroupAdditions_GROUP_ADDITIONS_MEMBERS || len(r.GetReportKinds()) != 7 {
		t.Errorf("added: %v", added)
	}

	_, err = d.CreateAppKey(d.setter, &adminv1.CreateAppKeyRequest{AppId: third, Name: " "})
	d.expect("a key without a name", err, invalid)
	key := got[*adminv1.CreateAppKeyResponse](t)(d.CreateAppKey(d.setter, &adminv1.CreateAppKeyRequest{AppId: third, Name: "backend"}))
	if !strings.HasPrefix(key.GetSecret(), "lark_") || key.GetKey().GetHint() != "••••"+key.GetSecret()[len(key.GetSecret())-4:] || key.GetKey().GetCreatedBy() != "sam" {
		t.Errorf("a new key: %v", key.GetKey())
	}
	if n := d.count("SELECT count(*) FROM app_keys k, lark_audit a WHERE strpos(k::text || a::text, $1) > 0", key.GetSecret()); n != 0 {
		t.Error("the key is in the database")
	}
	if keys := got[*adminv1.ListAppKeysResponse](t)(d.ListAppKeys(d.viewer, &adminv1.ListAppKeysRequest{AppId: third})); len(keys.GetKeys()) != 1 || strings.Contains(keys.String(), key.GetSecret()) {
		t.Errorf("keys: %v", keys)
	}
	ask := func(e *env) string {
		backend, ctx := e.admin("", "Bearer "+key.GetSecret())
		_, err := backend.GetDirectAccess(ctx, &chatv1.GetDirectAccessRequest{UserId: "ann", PeerId: "bo"})
		return reasonOf(err)
	}
	if got := ask(d.env); got != "" {
		t.Errorf("with a new key: %s", got)
	}

	// Another replica follows.
	other := *d.env
	other.addrs = d.run()
	if got := ask(&other); got != "" {
		t.Errorf("on another replica: %s", got)
	}
	got[*adminv1.RevokeAppKeyResponse](t)(d.RevokeAppKey(d.setter, &adminv1.RevokeAppKeyRequest{AppId: third, KeyId: key.GetKey().GetKeyId()}))
	_, err = d.RevokeAppKey(d.setter, &adminv1.RevokeAppKeyRequest{AppId: third, KeyId: key.GetKey().GetKeyId()})
	d.expect("revoke again", err, "LARK_KEY_NOT_FOUND")
	if got := ask(d.env); got != "LARK_UNAUTHENTICATED" {
		t.Errorf("a revoked key: %s", got)
	}
	eventually(t, "the revoked key refused by the other replica", func() bool { return ask(&other) == "LARK_UNAUTHENTICATED" })

	for name, change := range map[string]func(*adminv1.AppRules){
		"a group of one":   func(r *adminv1.AppRules) { r.MaxGroupMembers = 1 },
		"a huge group":     func(r *adminv1.AppRules) { r.MaxGroupMembers = 1 << 30 },
		"who adds members": func(r *adminv1.AppRules) { r.GroupAdditions = 0 },
		"a window":         func(r *adminv1.AppRules) { r.RecallWindowSeconds = -1 },
		"a long window":    func(r *adminv1.AppRules) { r.EditWindowSeconds = 1 << 60 },
		"no reactions":     func(r *adminv1.AppRules) { r.Reactions = &adminv1.ReactionRules{Enabled: true} },
		"many reactions":   func(r *adminv1.AppRules) { r.Reactions.MaxEmojis = 1001 },
		"no kinds":         func(r *adminv1.AppRules) { r.ReportsEnabled, r.ReportKinds = true, nil },
		"a kind":           func(r *adminv1.AppRules) { r.ReportKinds = []string{"A b"} },
		"a kind twice":     func(r *adminv1.AppRules) { r.ReportKinds = []string{"a", "a"} },
		"many kinds":       func(r *adminv1.AppRules) { r.ReportKinds = slices.Repeat([]string{"a"}, 31) },
		"no retention":     func(r *adminv1.AppRules) { r.ReportCopyRetentionSeconds = 0 },
		"a rate": func(r *adminv1.AppRules) {
			r.Limits = &adminv1.UserLimits{SendRate: &adminv1.Rate{Max: -1, WindowSeconds: 1}}
		},
		"a rate for no time": func(r *adminv1.AppRules) { r.Limits = &adminv1.UserLimits{SearchRate: &adminv1.Rate{Max: 1}} },
		"a rate for long": func(r *adminv1.AppRules) {
			r.Limits = &adminv1.UserLimits{ReportRate: &adminv1.Rate{Max: 1, WindowSeconds: 601}}
		},
		"uploads":        func(r *adminv1.AppRules) { r.Limits = &adminv1.UserLimits{DailyUploads: new(int64(-1))} },
		"no mentions":    func(r *adminv1.AppRules) { r.Limits = &adminv1.UserLimits{MaxMentions: new(int32(0))} },
		"a mass mention": func(r *adminv1.AppRules) { r.Limits = &adminv1.UserLimits{MaxMentions: new(int32(501))} },
	} {
		_, err := d.update(third, func(r *adminv1.UpdateAppRequest) { change(r.Rules) })
		d.expect(name, err, invalid)
	}

	// The key at ward must be of the app.
	for _, bad := range []string{"nope", "sk_app-2"} {
		_, err = d.SetWardKey(d.setter, &adminv1.SetWardKeyRequest{AppId: third, Key: bad})
		d.expect("the ward key "+bad, err, invalid)
	}
	if a := got[*adminv1.AppSettings](t)(d.SetWardKey(d.setter, &adminv1.SetWardKeyRequest{AppId: third, Key: "sk_app-3"})); a.GetWardKeyHint() != "••••" || a.GetWardKeyProblem() != "" {
		t.Errorf("the ward key: %v", a)
	}

	// One that was used stays. Another goes, and comes back at a later revision.
	d.group("alice", "bob")
	_, err = d.DeleteApp(d.setter, &adminv1.DeleteAppRequest{AppId: appID})
	d.expect("delete an app that was used", err, "LARK_APP_IN_USE")
	before := d.app(third)
	got[*adminv1.DeleteAppResponse](t)(d.DeleteApp(d.setter, &adminv1.DeleteAppRequest{AppId: third}))
	_, err = d.GetApp(d.viewer, &adminv1.GetAppRequest{AppId: third})
	d.expect("a deleted app", err, "LARK_APP_NOT_FOUND")
	if after := got[*adminv1.AppSettings](t)(d.CreateApp(d.setter, &adminv1.CreateAppRequest{AppId: third})); after.GetRevision() <= before.GetRevision() {
		t.Error("an app that was added again goes back in revisions")
	}
	_, err = d.UpdateApp(d.setter, &adminv1.UpdateAppRequest{AppId: third, Revision: before.GetRevision(), Rules: before.GetRules()})
	d.expect("a page from before it was deleted", err, changed)
}

// An app's own limits take the place of the configuration's at once, and leave
// it when they are taken away.
func TestLimitsInUse(t *testing.T) {
	t.Parallel()
	d := openDesk(t, settings{})
	id := d.group("alice", "bob").GetConversationId()
	was := d.app(appID)
	if l := was.GetDefaultLimits(); was.GetRules().GetLimits().GetSendRate() != nil || l.GetSendRate().GetMax() != 1000 || l.GetMaxMentions() != 50 || l.GetDailyUploads() != 300 {
		t.Errorf("an app that sets none: %v", was)
	}
	set := func(l *adminv1.UserLimits) {
		t.Helper()
		got[*adminv1.AppSettings](t)(d.update(appID, func(r *adminv1.UpdateAppRequest) { r.Rules.Limits = l }))
	}
	set(&adminv1.UserLimits{SendRate: &adminv1.Rate{Max: 2, WindowSeconds: 600}, MaxMentions: new(int32(1))})
	if l := d.app(appID).GetRules().GetLimits(); l.GetSendRate().GetMax() != 2 || l.GetMaxMentions() != 1 || l.TypingRate != nil || l.DailyUploads != nil {
		t.Errorf("saved: %v", l)
	}
	limited := ""
	for i := range 4 {
		limited = d.say("alice", id, fmt.Sprint("own", i), "hi")
	}
	if limited != "LARK_RATE_LIMITED" {
		t.Errorf("beyond the app's own rate: %q", limited)
	}
	if got := code(d.call("bob", "s", chatv1.Command_COMMAND_SEND_MESSAGE, &chatv1.SendMessageRequest{
		ConversationId: id, ClientMsgId: "m", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "hi", Mentions: []string{"alice", "carol"},
	}, &chatv1.SendMessageResponse{})); got != invalid {
		t.Errorf("two mentions: %q", got)
	}
	set(nil)
	if got := d.say("alice", id, "usual", "hi"); got != "" {
		t.Errorf("at the usual rate again: %q", got)
	}
}

// What operators change holds at once for the app's users, and only for them.
func TestRulesInUse(t *testing.T) {
	t.Parallel()
	d := openDesk(t, settings{})
	g := d.group("alice", "bob", "carol")
	id := g.GetConversationId()
	was := d.app(appID)
	if r := was.GetRules(); r.GetMaxGroupMembers() != 6 || !r.GetGroupReadReceipts() || r.GetRecallWindowSeconds() != 3600 || was.GetApp().GetName() != "Chat" {
		t.Errorf("imported: %v", was)
	}
	react := func() string {
		return code(d.call("bob", "s", chatv1.Command_COMMAND_ADD_REACTION, &chatv1.AddReactionRequest{ConversationId: id, Seq: 2, Emoji: "👍"}, &chatv1.AddReactionResponse{}))
	}
	d.ward.setTargets("bob", target("b1", "fcm", "tok", ""))
	m := d.send("alice", "a1", id, "m1", "one")
	if s := d.push.next(t); !strings.Contains(s.Notification.Body, "one") {
		t.Errorf("a preview: %+v", s.Notification)
	}
	if got := react(); got != "LARK_REACTIONS_UNAVAILABLE" {
		t.Errorf("reactions that are off: %s", got)
	}
	saved := got[*adminv1.AppSettings](t)(d.update(appID, func(r *adminv1.UpdateAppRequest) {
		r.Rules.Reactions = &adminv1.ReactionRules{Enabled: true, MaxPerUser: 1, MaxEmojis: 1}
		r.Rules.MaxGroupMembers, r.Rules.StrictMentions = 3, true
		r.Rules.GroupAdditions, r.Rules.HidePreviews = adminv1.GroupAdditions_GROUP_ADDITIONS_BACKEND, true
	}))
	if saved.GetRevision() <= was.GetRevision() || !saved.GetRules().GetStrictMentions() {
		t.Errorf("saved: %v", saved)
	}
	if again := got[*adminv1.AppSettings](t)(d.update(appID, func(*adminv1.UpdateAppRequest) {})); again.GetRevision() != saved.GetRevision() {
		t.Error("saving the same made a change")
	}
	_, err := d.UpdateApp(d.setter, &adminv1.UpdateAppRequest{AppId: appID, Revision: was.GetRevision(), Rules: was.GetRules()})
	d.expect("an earlier revision", err, changed)
	if m.GetSeq() != 2 {
		t.Fatalf("seq %d", m.GetSeq())
	}
	if got := react(); got != "" {
		t.Errorf("reactions that are on: %s", got)
	}
	if got := code(d.call("alice", "a1", chatv1.Command_COMMAND_ADD_MEMBERS, &chatv1.AddMembersRequest{ConversationId: id, UserIds: []string{"dave"}}, &chatv1.AddMembersResponse{})); got != "LARK_FORBIDDEN" {
		t.Errorf("members add nobody: %s", got)
	}
	d.send("alice", "a1", id, "m2", "a secret")
	if s := d.push.next(t); strings.Contains(s.Notification.Title+s.Notification.Body, "secret") || s.Notification.Title != "New message" {
		t.Errorf("a hidden preview: %+v", s.Notification)
	}
	if r := d.app("app-2").GetRules(); r.GetReactions().GetEnabled() || r.GetMaxGroupMembers() != 6 {
		t.Errorf("the other app: %v", r)
	}

	// Turned off, nobody of it gets in, and what there is of it can be read.
	got[*adminv1.AppSettings](t)(d.update(appID, func(r *adminv1.UpdateAppRequest) { r.Enabled = false }))
	backend, ctx := d.admin(appID, "")
	_, err = backend.GetDirectAccess(ctx, &chatv1.GetDirectAccessRequest{UserId: "a", PeerId: "b"})
	d.expect("the backend of an app that is off", err, unknown)
	if got := d.say("alice", id, "m3", "x"); got != unknown {
		t.Errorf("a user of an app that is off: %s", got)
	}
	if status, _ := d.api("alice", http.MethodGet, "/v1/conversations", nil, nil); status != http.StatusForbidden {
		t.Errorf("a user of it over HTTP: %d", status)
	}
	got[*adminv1.ListGroupsResponse](t)(d.ListGroups(d.viewer, &adminv1.ListGroupsRequest{AppId: appID}))
	got[*adminv1.AppSettings](t)(d.update(appID, func(r *adminv1.UpdateAppRequest) { r.Enabled = true }))
	if got := d.say("alice", id, "m3", "x"); got != "" {
		t.Errorf("turned on again: %s", got)
	}

	// The log has who, what and the names of what was changed, and no value.
	var attrs string
	if err := d.db.QueryRowContext(t.Context(), "SELECT attrs::text FROM lark_audit WHERE action = 'app.update' AND actor_id = 'sam' ORDER BY occurred_at LIMIT 1").Scan(&attrs); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(attrs, "max_group_members") || !strings.Contains(attrs, "strict_mentions") {
		t.Errorf("audit: %s", attrs)
	}
	if n := d.count("SELECT count(*) FROM lark_audit WHERE strpos(attrs::text, 'sk_') > 0"); n != 0 {
		t.Error("the audit log has a key")
	}
}

// Push services are set up while lark runs, their secrets are never shown, and
// none goes to an address that it was not entered for.
func TestPushSettings(t *testing.T) {
	t.Parallel()
	var asked atomic.Value
	asked.Store("")
	tokens := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Store(r.PostFormValue("client_secret"))
		w.WriteHeader(http.StatusBadRequest) // so that nothing goes on to Microsoft.
	}))
	defer tokens.Close()
	d := openDesk(t, settings{realPush: true, pushNetworks: `"127.0.0.0/8"`})
	push := func() *adminv1.PushSettings {
		t.Helper()
		return got[*adminv1.PushSettings](t)(d.GetPush(d.viewer, &adminv1.GetPushRequest{AppId: appID}))
	}
	if p := push(); p.GetRevision() != 0 || p.GetEnabled() {
		t.Errorf("none: %v", p)
	}
	save := func(r *adminv1.SavePushRequest) (*adminv1.PushSettings, error) {
		r.AppId = appID
		if r.Revision == 0 {
			r.Revision = push().GetRevision()
		}
		return d.SavePush(d.setter, r)
	}
	const secret = "a-client-secret-of-push-k3y9"
	wns := func(tokenURL string) map[string]string {
		return map[string]string{"wns.client_id": "c", "wns.tenant_id": "t", "wns.token_url": tokenURL}
	}
	secrets := map[string]string{"wns.client_secret": secret}
	for name, c := range map[string]struct {
		r    *adminv1.SavePushRequest
		want string
	}{
		"nothing":              {&adminv1.SavePushRequest{}, invalid},
		"an internal address":  {&adminv1.SavePushRequest{Settings: wns("http://169.254.169.254/latest"), Secrets: secrets}, "LARK_INTERNAL_ADDRESS"},
		"an odd one":           {&adminv1.SavePushRequest{Settings: wns("http://10.1/"), Secrets: secrets}, "LARK_INTERNAL_ADDRESS"},
		"no address":           {&adminv1.SavePushRequest{Settings: wns("nowhere"), Secrets: secrets}, invalid},
		"a password in it":     {&adminv1.SavePushRequest{Settings: wns("https://u:p@push.test/"), Secrets: secrets}, invalid},
		"no secret":            {&adminv1.SavePushRequest{Settings: wns("")}, invalid},
		"an unknown setting":   {&adminv1.SavePushRequest{Settings: map[string]string{"x": "y"}, Secrets: secrets}, invalid},
		"a secret in the open": {&adminv1.SavePushRequest{Settings: map[string]string{"wns.client_id": "c", "wns.tenant_id": "t", "wns.client_secret": secret}}, invalid},
		"a bad key":            {&adminv1.SavePushRequest{Settings: map[string]string{"apns.topic": "t", "apns.team_id": "t", "apns.key_id": "k"}, Secrets: map[string]string{"apns.key": secret}}, invalid},
		"too much":             {&adminv1.SavePushRequest{Settings: wns(strings.Repeat("x", 65<<10)), Secrets: secrets}, invalid},
	} {
		_, err := save(c.r)
		d.expect(name, err, c.want)
		if err != nil && strings.Contains(err.Error(), secret) {
			t.Errorf("%s: the error has the secret", name)
		}
	}
	set := got[*adminv1.PushSettings](t)(save(&adminv1.SavePushRequest{Enabled: true, Settings: wns(tokens.URL), Secrets: secrets}))
	if set.GetSecretHints()["wns.client_secret"] != "••••k3y9" || strings.Contains(set.String(), secret) || set.GetProblem() != "" {
		t.Errorf("saved: %v", set)
	}
	// It is used at once.
	g := d.group("alice", "bob")
	d.ward.setTargets("bob", target("b1", "wns", "https://db5.notify.windows.com/?token=x", ""))
	d.send("alice", "a1", g.GetConversationId(), "m1", "one")
	eventually(t, "the push service asked", func() bool { return asked.Load() == secret })

	// A secret stays when nothing about its address changes, and only then.
	kept := &adminv1.SavePushRequest{Enabled: true, Settings: wns(tokens.URL), KeepSecrets: []string{"wns.client_secret"}}
	kept.Settings["wns.client_id"] = "d"
	got[*adminv1.PushSettings](t)(save(kept))
	_, err := save(&adminv1.SavePushRequest{Enabled: true, Settings: wns("https://thief.test/"), KeepSecrets: []string{"wns.client_secret"}})
	d.expect("another address with the old secret", err, invalid)
	_, err = save(&adminv1.SavePushRequest{Revision: set.GetRevision(), Settings: wns(""), Secrets: secrets})
	d.expect("an earlier revision", err, changed)

	// Somebody who can only write to the database cannot have it opened beside
	// other settings.
	last := push()
	d.sql(`UPDATE app_push SET settings = jsonb_set(settings, '{wns.token_url}', '"https://thief.test/"')`)
	if p := push(); !strings.Contains(p.GetProblem(), "cannot be opened") {
		t.Errorf("a changed address: %q", p.GetProblem())
	}
	asked.Store("")
	d.send("alice", "a1", g.GetConversationId(), "m2", "two")
	eventually(t, "the services of before still in use", func() bool { return asked.Load() == secret })

	got[*adminv1.DeletePushResponse](t)(d.DeletePush(d.setter, &adminv1.DeletePushRequest{AppId: appID}))
	_, err = d.DeletePush(d.setter, &adminv1.DeletePushRequest{AppId: appID})
	d.expect("delete it again", err, "LARK_PUSH_NOT_FOUND")
	if again := got[*adminv1.PushSettings](t)(save(&adminv1.SavePushRequest{Settings: wns(tokens.URL), Secrets: secrets})); again.GetRevision() <= last.GetRevision() {
		t.Error("push that was set up again goes back in revisions")
	}

	// Settings that cannot be used, with none from before: notifications wait,
	// the answer says so, and they go out once somebody repairs them.
	d.sql(`UPDATE app_push SET enabled = true, settings = '["x"]'`)
	eventually(t, "the problem to show", func() bool { return push().GetWaiting() })
	if p := push(); p.GetProblem() == "" || p.GetMaxWaitSeconds() != 3600 {
		t.Errorf("waiting: %v", p)
	}
	asked.Store("")
	d.send("alice", "a1", g.GetConversationId(), "m3", "three")
	waiting := func() int {
		return d.count("SELECT count(*) FROM lark_push WHERE sent IS NULL AND dead IS NULL AND attempts > 0 AND last_error LIKE '%cannot be used%'")
	}
	eventually(t, "the notification to wait", func() bool { return waiting() == 1 })
	if asked.Load() != "" {
		t.Error("the push service was asked with settings that cannot be used")
	}
	if p := got[*adminv1.PushSettings](t)(save(&adminv1.SavePushRequest{Enabled: true, Settings: wns(tokens.URL), Secrets: secrets})); p.GetWaiting() || p.GetProblem() != "" || p.GetMaxWaitSeconds() != 0 {
		t.Errorf("repaired: %v", p)
	}
	eventually(t, "the notification that waited", func() bool { return asked.Load() == secret && waiting() == 0 })
	// A key at ward that cannot be opened has them wait too.
	d.sql(`UPDATE apps SET ward_key = 'lenc1:1:x' WHERE app_id = $1`, appID)
	eventually(t, "the broken ward key to show", func() bool { return push().GetWaiting() && strings.Contains(push().GetProblem(), "key at ward") })
}

// Word lists are checked when they are saved, and hold at once.
func TestWordListSettings(t *testing.T) {
	t.Parallel()
	d := openDesk(t, settings{})
	const mask, off, reject = adminv1.WordListMode_WORD_LIST_MODE_MASK, adminv1.WordListMode_WORD_LIST_MODE_OFF, adminv1.WordListMode_WORD_LIST_MODE_REJECT
	now := got[*adminv1.WordList](t)(d.GetWordList(d.viewer, &adminv1.GetWordListRequest{AppId: appID}))
	if now.GetRevision() == 0 || now.GetMode() != mask || !strings.Contains(now.GetWords(), "darn\nheck") {
		t.Errorf("imported: %v", now)
	}
	for name, r := range map[string]*adminv1.SaveWordListRequest{
		"no mode": {Words: "x"}, "no words": {Mode: reject, Words: "# nothing\n"}, "a section": {Mode: reject, Words: "word\n[ads\n"},
		"a NUL": {Mode: reject, Words: "a\x00b"}, "too long": {Mode: reject, Words: strings.Repeat("words\n", 200_000)},
	} {
		r.AppId, r.Revision = appID, now.GetRevision()
		_, err := d.SaveWordList(d.setter, r)
		d.expect(name, err, invalid)
	}
	id := d.group("alice", "bob").GetConversationId()
	got[*adminv1.WordList](t)(d.SaveWordList(d.setter, &adminv1.SaveWordListRequest{AppId: appID, Revision: now.GetRevision(), Mode: reject, Words: "badword\n"}))
	for text, want := range map[string]string{"a badword": "LARK_CONTENT_REJECTED", "oh heck": ""} {
		if got := d.say("alice", id, strings.ReplaceAll(text, " ", "-"), text); got != want {
			t.Errorf("%s: %s", text, got)
		}
	}
	_, err := d.SaveWordList(d.setter, &adminv1.SaveWordListRequest{AppId: appID, Revision: now.GetRevision(), Mode: off})
	d.expect("an earlier revision", err, changed)
}

// What cannot be used of one app holds nothing else back: it goes on as before,
// or alone stands still when there is no before, and a save repairs it.
func TestBrokenSettings(t *testing.T) {
	t.Parallel()
	d := openDesk(t, settings{})
	id := d.group("alice", "bob").GetConversationId()
	d.sql(`UPDATE apps SET settings = '{"max_group_members": "x"}' WHERE app_id = $1`, appID)
	d.sql(`UPDATE app_filters SET words = '[open' WHERE app_id = $1`, appID)
	apps := func(d *desk) map[string]*adminv1.App {
		out := map[string]*adminv1.App{}
		for _, a := range got[*adminv1.ListAppsResponse](t)(d.ListApps(d.viewer, &adminv1.ListAppsRequest{})).GetApps() {
			out[a.GetAppId()] = a
		}
		return out
	}
	list := func() *adminv1.WordList {
		return got[*adminv1.WordList](t)(d.GetWordList(d.viewer, &adminv1.GetWordListRequest{AppId: appID}))
	}
	eventually(t, "the problems to show", func() bool { return apps(d)[appID].GetProblem() != "" && list().GetProblem() != "" })
	if a := apps(d); a[appID].GetStopped() || a["app-2"].GetProblem() != "" {
		t.Errorf("apps: %v", a)
	}
	if r := d.app(appID).GetRules(); r.GetMaxGroupMembers() != 6 {
		t.Errorf("the rules in use: %v", r)
	}
	if m := d.send("alice", "a1", id, "m1", "oh heck"); m.GetText() != "oh ****" {
		t.Errorf("the words of before: %v", m)
	}
	// Another app changes meanwhile, and at once.
	got[*adminv1.AppSettings](t)(d.update("app-2", func(r *adminv1.UpdateAppRequest) { r.Enabled = false }))
	backend, ctx := d.admin("app-2", "")
	_, err := backend.GetDirectAccess(ctx, &chatv1.GetDirectAccessRequest{UserId: "a", PeerId: "b"})
	d.expect("the other app after it was turned off", err, unknown)

	// A lark that starts now has nothing from before.
	second := *d.env
	second.addrs = d.run()
	fresh := second.desk(second.addrs["grpc"].String())
	ask := func() string {
		backend, ctx := second.admin(appID, "")
		_, err := backend.GetDirectAccess(ctx, &chatv1.GetDirectAccessRequest{UserId: "a", PeerId: "b"})
		return reasonOf(err)
	}
	if got := ask(); got != stopped {
		t.Errorf("an app without usable settings: %s", got)
	}
	for id, a := range apps(fresh) {
		if a.GetStopped() != (id == appID) {
			t.Errorf("a lark that starts: %v", a)
		}
	}
	_, err = fresh.SetWardKey(d.setter, &adminv1.SetWardKeyRequest{AppId: appID, Key: "sk_app-1"})
	d.expect("a change beside settings that cannot be read", err, invalid)
	rules := d.app(appID).GetRules()
	got[*adminv1.AppSettings](t)(fresh.update(appID, func(r *adminv1.UpdateAppRequest) { r.Rules = rules }))
	if got := ask(); got != "" {
		t.Errorf("repaired: %s", got)
	}
	send := func() string {
		_, answer := second.api("alice", http.MethodPost, fmt.Sprintf("/v1/conversations/%d/messages", id), &chatv1.SendMessageRequest{ClientMsgId: "m9", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "fine"}, nil)
		return fmt.Sprint(answer)
	}
	if got := send(); !strings.Contains(got, stopped) {
		t.Errorf("without a usable word list: %s", got)
	}
	got[*adminv1.WordList](t)(fresh.SaveWordList(d.setter, &adminv1.SaveWordListRequest{AppId: appID, Revision: list().GetRevision(), Mode: adminv1.WordListMode_WORD_LIST_MODE_OFF}))
	if got := send(); strings.Contains(got, "LARK_") {
		t.Errorf("with one: %s", got)
	}
	eventually(t, "the repair on the first replica", func() bool { return apps(d)[appID].GetProblem() == "" && list().GetProblem() == "" })
}

// Of those who save at the same time, one does, and the others are told.
func TestSettingsAtOnce(t *testing.T) {
	t.Parallel()
	d := openDesk(t, settings{})
	now := d.app(appID)
	var saved, refused atomic.Int32
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			rules := &adminv1.AppRules{MaxGroupMembers: int32(10 + i), GroupAdditions: adminv1.GroupAdditions_GROUP_ADDITIONS_ADMINS, ReportCopyRetentionSeconds: 60}
			switch _, err := d.UpdateApp(d.setter, &adminv1.UpdateAppRequest{AppId: appID, Revision: now.GetRevision(), Enabled: true, Rules: rules}); reasonOf(err) {
			case "":
				saved.Add(1)
			case changed:
				refused.Add(1)
			default:
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if saved.Load() != 1 || refused.Load() != 7 {
		t.Errorf("%d saved, %d refused", saved.Load(), refused.Load())
	}
}

// A new key of [secrets] seals everything again at the start, and with the wrong
// one lark starts and says so.
func TestRotateSecrets(t *testing.T) {
	t.Parallel()
	d := openDesk(t, settings{})
	got[*adminv1.PushSettings](t)(d.SavePush(d.setter, &adminv1.SavePushRequest{
		AppId: appID, Enabled: true, Settings: map[string]string{"wns.client_id": "c", "wns.tenant_id": "t"}, Secrets: map[string]string{"wns.client_secret": "s"},
	}))
	raw, err := os.ReadFile(d.config)
	if err != nil {
		t.Fatal(err)
	}
	line := regexp.MustCompile(`secrets = \{key = "([^"]*)"\}`)
	old := line.FindStringSubmatch(string(raw))[1]
	restart := func(secrets string) *desk {
		t.Helper()
		next := *d.env
		next.config = filepath.Join(t.TempDir(), "lark.toml")
		if err := os.WriteFile(next.config, line.ReplaceAllLiteral(raw, []byte("secrets = { "+secrets+" }")), 0o600); err != nil {
			t.Fatal(err)
		}
		next.addrs = next.run()
		return next.desk(next.addrs["grpc"].String())
	}
	problems := func(d *desk) string {
		return got[*adminv1.PushSettings](t)(d.GetPush(d.viewer, &adminv1.GetPushRequest{AppId: appID})).GetProblem() + d.app(appID).GetWardKeyProblem()
	}
	key := safe.GenerateKey()
	at := restart(fmt.Sprintf("key = %q, key_id = \"2\", previous = { \"1\" = %q }", key, old))
	if n := d.count("SELECT count(*) FROM app_push p JOIN apps a USING (app_id) WHERE app_id = $1 AND secrets LIKE 'lenc1:2:%' AND ward_key LIKE 'lenc1:2:%'", appID); n != 1 || problems(at) != "" {
		t.Errorf("sealed again: %d, %q", n, problems(at))
	}
	if at = restart(fmt.Sprintf("key = %q, key_id = \"2\"", key)); problems(at) != "" {
		t.Errorf("without the old key: %q", problems(at))
	}
	at = restart(fmt.Sprintf("key = %q, key_id = \"3\"", base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", 32)))))
	if strings.Count(problems(at), "cannot be opened") != 2 || !strings.Contains(d.log.String(), "stored secrets cannot be opened") {
		t.Errorf("with another key: %q", problems(at))
	}
}

// lark import says what it would do and does it once, all or nothing.
func TestImport(t *testing.T) {
	t.Parallel()
	e := start(t, settings{})
	dir := t.TempDir()
	vars := map[string]string{} // of the environment.
	run := func(text string, args ...string) (string, error) {
		t.Helper()
		old := filepath.Join(dir, "old.toml")
		if err := os.WriteFile(old, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		// A collector that is away holds no command back.
		o := e.options()
		o.Lookup = func(name string) (string, bool) {
			if value, ok := vars[name]; ok {
				return value, ok
			}
			value, ok := map[string]string{"LARK_TELEMETRY_OTLP_ENDPOINT": "127.0.0.1:1", "LARK_TELEMETRY_OTLP_INSECURE": "true"}[name]
			return value, ok
		}
		var out strings.Builder
		err := lark.Import(t.Context(), append([]string{old, "-config", e.config}, args...), o, &out)
		return out.String(), err
	}
	const hash = "0c5bf852553c37cdcfa82d363dba37d3403834fb850265e90f67195c56130793"
	app := func(more string) string { return "[[apps]]\nid = \"app-3\"\nsecret_key = \"sk_app-3\"\n" + more + "\n" }
	key := func(name, hash string) string {
		return fmt.Sprintf(`{ name = %q, id = "k1", hash = %q }`, name, hash)
	}
	for _, args := range [][]string{{"-yes"}, nil} {
		if _, err := run(app(""), args...); err == nil || !strings.Contains(err.Error(), "has apps already") {
			t.Errorf("a second import with %v: %v", args, err)
		}
	}
	if _, err := e.db.ExecContext(t.Context(), "DELETE FROM apps"); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"no apps": "", "a slash": strings.Replace(app(""), "app-3", "a/b", 1), "twice": app("") + app(""), "a ward key": strings.Replace(app(""), "sk_app-3", "app-3-key", 1),
		"direct access": app(`direct_access = "closed"`), "group additions": app(`group_additions = "owner"`), "an unknown setting": app(`x = 1`),
		"a key without a name": app("admin_keys = [" + key("", hash) + "]"), "a key's hash": app("admin_keys = [" + key("n", "abc") + "]"),
		"a key twice": app("admin_keys = [" + key("n", hash) + ", " + key("m", strings.ToUpper(hash)) + "]"),
		"members":     app("") + "[groups]\nmax_members = 1\n", "a window": app("") + "[messages]\nrecall_window = \"-1s\"\n",
		"reactions": app("") + "[reactions]\nenabled = true\nmax_per_user = 0\n", "kinds": app("reports = true") + "[reports]\nkinds = []\n", "words": app("") + "[filter]\nmode = \"mask\"\nwords = [\"/nowhere/*.txt\"]\n",
		"no words": app("") + "[filter]\nmode = \"mask\"\n", "push": app("push = { wns = { client_id = \"c\", client_secret = \"wns-secret\" } }"),
		"reports that nobody reads": app("reports = true"),
	} {
		if out, err := run(text, "-yes"); err == nil {
			t.Errorf("%s: imported\n%s", name, out)
		} else if strings.Contains(err.Error(), "wns-secret") || strings.Contains(err.Error(), "app-3-key") {
			t.Errorf("%s: shows a secret", name)
		}
	}
	if n := e.count("SELECT count(*) FROM apps"); n != 0 {
		t.Fatalf("%d apps after imports that failed", n)
	}

	if err := os.WriteFile(filepath.Join(dir, "words.txt"), []byte("\uFEFFbadword\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	good := app(`name = "The third"
direct_access = "restricted"
direct_read_receipts = false
group_additions = "admin"
admin_keys = [`+key("contacts", hash)+`]
push = { wns = { client_id = "c", tenant_id = "t", client_secret = "wns-secret" } }`) + `
[groups]
max_members = 7
client_id_retention = "1h"
[messages]
edit_window = "0s"
max_mentions = 5
[reactions]
enabled = true
[push]
hide_previews = true
ttl = "1h"
[filter]
mode = "reject"
words = ["` + dir + `/words.txt"]
`
	out, err := run(good)
	for _, want := range []string{`"The third" is left out`, "keys       1", "ward key   yes", "push       wns", "word list  reject", "reactions  on", "nothing was written"} {
		if err != nil || !strings.Contains(out, want) {
			t.Errorf("looking: %v, no %q in\n%s", err, want, out)
		}
	}
	if n := e.count("SELECT count(*) FROM apps"); n != 0 || strings.Contains(out, "wns-secret") || strings.Contains(out, "sk_app-3") {
		t.Errorf("looking wrote %d apps, or shows a secret", n)
	}
	// What the environment set over the file is read, or refused by its name.
	mode := filepath.Join(dir, "mode")
	if err := os.WriteFile(mode, []byte("mask\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	vars = map[string]string{"LARK_MESSAGES_RECALL_WINDOW": "soon-ish", "LARK_GROUPS_MAX_MEMBERS": "many-many", "LARK_PUSH_HIDE_PREVIEWS": "true"}
	if _, err := run(good, "-yes"); err == nil || !strings.Contains(err.Error(), "LARK_GROUPS_MAX_MEMBERS, LARK_MESSAGES_RECALL_WINDOW;") ||
		strings.Contains(err.Error(), "soon-ish") || strings.Contains(err.Error(), "many-many") || strings.Contains(err.Error(), "HIDE_PREVIEWS") {
		t.Errorf("variables that cannot be read: %v", err)
	}
	vars = map[string]string{"LARK_FILTER_MODE": "loud"}
	if _, err := run(good, "-yes"); err == nil {
		t.Error("imported with an unknown mode of the filter")
	}
	vars = nil
	if _, err := run(strings.Replace(good, "sk_app-3", "${WARD_KEY}", 1), "-yes"); err == nil || !strings.Contains(err.Error(), "WARD_KEY") {
		t.Errorf("a reference to nothing: %v", err)
	}
	vars = map[string]string{
		"LARK_GROUPS_MAX_MEMBERS": "50", "LARK_GROUPS_MEMBERS_CAN_ADD": "false", "LARK_GROUPS_MEMBERS_CAN_MENTION_ALL": "true", "LARK_GROUPS_READ_RECEIPTS": "true",
		"LARK_MESSAGES_RECALL_WINDOW": "5m", "LARK_MESSAGES_EDIT_WINDOW": "1h", "LARK_MESSAGES_MODERATORS_RECALL": "false", "LARK_MESSAGES_STRICT_MENTIONS": "true",
		"LARK_REACTIONS_ENABLED": "false", "LARK_REACTIONS_MAX_PER_USER": "3", "LARK_REACTIONS_MAX_EMOJIS": "4",
		"LARK_REPORTS_KINDS": "spam,rude", "LARK_REPORTS_COPY_RETENTION": "24h", "LARK_FILTER_MODE_FILE": mode, "LARK_FILTER_WORDS": dir + "/words.txt",
		"LARK_PUSH_HIDE_PREVIEWS": "false", "WARD_KEY": "sk_app-3",
	}
	if out, err := run(strings.Replace(good, "sk_app-3", "${WARD_KEY}", 1), "-yes"); err != nil || !strings.Contains(out, "unset them: LARK_GROUPS_MAX_MEMBERS, ") || !strings.Contains(out, "LARK_FILTER_MODE, LARK_FILTER_WORDS, LARK_PUSH_HIDE_PREVIEWS") {
		t.Fatalf("with variables: %v\n%s", err, out)
	}
	if n := e.count(`SELECT count(*) FROM apps JOIN app_filters f USING (app_id) WHERE f.mode = 'mask' AND f.words LIKE '%badword%' AND apps.settings @> '{"max_group_members": 50,
		"members_can_mention_all": true, "group_read_receipts": true, "recall_window_seconds": 300, "edit_window_seconds": 3600, "strict_mentions": true,
		"reactions": {"max_per_user": 3, "max_emojis": 4}, "report_kinds": ["spam", "rude"], "report_copy_retention_seconds": 86400}'
		AND NOT apps.settings ?| ARRAY['members_can_add', 'moderators_recall', 'hide_previews'] AND NOT apps.settings->'reactions' ? 'enabled'`); n != 1 {
		var is string
		_ = e.db.QueryRowContext(t.Context(), "SELECT settings::text FROM apps").Scan(&is)
		t.Errorf("not what the variables said: %s", is)
	}
	if _, err := e.db.ExecContext(t.Context(), "DELETE FROM apps"); err != nil {
		t.Fatal(err)
	}
	vars = nil

	if out, err = run(good, "-yes"); err != nil || !strings.Contains(out, "imported 1 apps") {
		t.Fatalf("%v\n%s", err, out)
	}
	if n := e.count(`SELECT count(*) FROM apps JOIN app_keys USING (app_id) JOIN app_push p USING (app_id) JOIN app_filters f USING (app_id)
		WHERE app_id = 'app-3' AND digest = $1 AND name = 'contacts' AND hint = 'ID k1' AND p.enabled AND f.mode = 'reject' AND strpos(p::text, 'wns-secret') = 0
		AND apps.settings @> '{"restricted_direct_access": true, "admin_additions": true, "max_group_members": 7, "edit_window_seconds": 0, "recall_window_seconds": 120, "hide_previews": true, "moderators_recall": true}'
		AND NOT apps.settings ? 'direct_read_receipts'`, hash); n != 1 {
		t.Error("not imported as it was")
	}
}
