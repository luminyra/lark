//go:build integration

package e2e

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	adminv1 "github.com/luminyra/lark/api/gen/go/lark/admin/v1"
	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/lark/event"
	"github.com/luminyra/seal"
	"github.com/luminyra/seal/pass"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const consoleApp = "luminyra-console"

// withConsole are the settings of a lark with a console, and reports in app-1.
func withConsole() settings {
	return settings{app: "name = \"Old name\"\nreports = true", extra: `
[console]
app = "` + consoleApp + `"
cors_origins = ["https://console.test"]

[reports]
kinds = ["spam", "hate"]
`}
}

// operator is an access token of the console's app with roles.
func (e *env) operator(user string, roles ...string) string {
	e.t.Helper()
	tok, err := e.ward.signer.Sign(context.Background(), seal.Token{Subject: user, Audience: []string{consoleApp}, TTL: time.Hour, Extra: map[string]any{
		"sid": "s-1", "roles": roles, "preferred_username": "name-of-" + user,
	}})
	if err != nil {
		e.t.Fatal(err)
	}
	return tok
}

func (e *env) dial() *grpc.ClientConn {
	e.t.Helper()
	conn, err := grpc.NewClient(e.addrs["grpc"].String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// ask calls the console's API over HTTP as the operator of token, and returns
// the status and the body, which it decodes into out unless that is nil.
func (e *env) ask(token, method, path string, in, out proto.Message) (int, string) {
	e.t.Helper()
	var body io.Reader
	if in != nil {
		b, err := protojson.Marshal(in)
		if err != nil {
			e.t.Fatal(err)
		}
		body = strings.NewReader(string(b))
	}
	req, err := http.NewRequestWithContext(e.t.Context(), method, "http://"+e.addrs["http"].String()+"/v1/admin/"+path, body)
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusOK && out != nil {
		if err := protojson.Unmarshal(data, out); err != nil {
			e.t.Fatalf("%s %s: %v: %s", method, path, err, data)
		}
	}
	return resp.StatusCode, string(data)
}

// TestConsoleAccess calls every method of the console's service as everyone
// who might try, and the other services with an operator's token.
func TestConsoleAccess(t *testing.T) {
	t.Parallel()
	e := start(t, withConsole())
	conn := e.dial()
	code := func(ctx context.Context, token, method string) codes.Code {
		if token != "" {
			ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
		}
		// An empty request suits every method: what it lacks comes after the
		// caller is let in.
		return status.Code(conn.Invoke(ctx, method, &emptypb.Empty{}, &emptypb.Empty{}))
	}
	admin, viewer := e.operator("root", "lark.admin"), e.operator("eve", "lark.viewer")
	changes := []string{
		"SetGroupSilence", "DisbandGroup", "SetMemberSilence", "RemoveGroupMember", "OpenReportMessages", "RecallReportedMessage", "SettleReport",
	}
	setter := e.operator("sam", "lark.settings")
	ofSettings := []string{"CreateApp", "UpdateApp", "SetWardKey", "DeleteApp", "CreateAppKey", "RevokeAppKey", "SavePush", "DeletePush", "SaveWordList"}
	seen := 0
	for _, m := range adminv1.AdminService_ServiceDesc.Methods {
		method := "/lark.admin.v1.AdminService/" + m.MethodName
		for who, token := range map[string]string{"no one": "", "an app's backend": e.adminKeys[appID], "a user": e.ward.token("root", "s"), "nonsense": "x.y.z"} {
			if got := code(t.Context(), token, method); got != codes.Unauthenticated {
				t.Errorf("%s as %s: %s", m.MethodName, who, got)
			}
		}
		// Whatever a gateway signs, it makes nobody an operator.
		md := metadata.MD{}
		if err := e.gateway.Write(mdCarrier(md), pass.Identity{Issuer: issuer, Subject: "root", App: consoleApp, AuthMethod: "jwt", Roles: []string{"lark.admin"}}); err != nil {
			t.Fatal(err)
		}
		if got := code(metadata.NewOutgoingContext(t.Context(), md), "", method); got != codes.Unauthenticated {
			t.Errorf("%s by a gateway's word: %s", m.MethodName, got)
		}
		for who, token := range map[string]string{
			"no role": e.operator("mallory"), "another's role": e.operator("mallory", "admin", "bell.admin"), "a machine": e.operator("machine_1", "lark.admin"),
		} {
			if got := code(t.Context(), token, method); got != codes.PermissionDenied {
				t.Errorf("%s with %s: %s", m.MethodName, who, got)
			}
		}
		denied := code(t.Context(), viewer, method) == codes.PermissionDenied
		if denied != slices.Contains(append(changes, ofSettings...), m.MethodName) {
			t.Errorf("%s as a viewer: denied %v", m.MethodName, denied)
		}
		if denied {
			seen++
		}
		// Neither who acts on people nor who changes settings may do the other's.
		for who, may := range map[string]bool{admin: !slices.Contains(ofSettings, m.MethodName), setter: !slices.Contains(changes, m.MethodName)} {
			got := code(t.Context(), who, method)
			if bad := []codes.Code{codes.Unauthenticated, codes.Unimplemented, codes.Internal, codes.Unknown}; slices.Contains(bad, got) || may == (got == codes.PermissionDenied) {
				t.Errorf("%s as an admin or a setter: %s, may %v", m.MethodName, got, may)
			}
		}
	}
	if seen != len(changes)+len(ofSettings) {
		t.Errorf("a viewer is refused %d methods, not %d", seen, len(changes)+len(ofSettings))
	}
	for _, method := range []string{"/lark.chat.v1.ChatService/ListConversations", "/lark.chat.v1.ChatService/PullMessages", "/lark.chat.v1.AdminService/GetDirectAccess"} {
		if got := code(t.Context(), admin, method); got != codes.Unauthenticated {
			t.Errorf("%s as an operator: %s", method, got)
		}
	}
	var me adminv1.Operator
	if c, _ := e.ask(viewer, http.MethodGet, "operator", nil, &me); c != 200 || me.GetUserId() != "eve" || me.GetName() != "name-of-eve" || me.GetAdmin() {
		t.Errorf("operator: %d %v", c, &me)
	}
	var apps adminv1.ListAppsResponse
	if c, _ := e.ask(viewer, http.MethodGet, "apps", nil, &apps); c != 200 || len(apps.GetApps()) != 2 || apps.GetApps()[0].GetName() != "Chat" || !apps.GetApps()[0].GetReports() ||
		apps.GetApps()[1].GetReports() || apps.GetApps()[1].GetName() != "app-2" || !slices.Equal(apps.GetApps()[0].GetReportKinds(), []string{"spam", "hate"}) {
		t.Errorf("apps: %d %v", c, &apps)
	}

	// Only pages of the configured origin may call it, and only it.
	const allow = "Access-Control-Allow-Origin"
	send := func(method, path string, headers map[string]string) (int, http.Header) {
		req, err := http.NewRequestWithContext(t.Context(), method, "http://"+e.addrs["http"].String()+path, strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode, resp.Header
	}
	preflight := func(origin, path string) (int, http.Header) {
		return send(http.MethodOptions, path, map[string]string{"Origin": origin, "Access-Control-Request-Method": "POST", "Access-Control-Request-Headers": "authorization,content-type"})
	}
	if c, h := preflight("https://console.test", "/v1/admin/apps/app-1/reports/1:settle"); c != 204 || h.Get(allow) != "https://console.test" {
		t.Errorf("preflight: %d %v", c, h)
	}
	for _, x := range [][2]string{{"https://evil.test", "/v1/admin/operator"}, {"https://console.test", "/v1/conversations"}} {
		if c, h := preflight(x[0], x[1]); c < 400 || h.Get(allow) != "" {
			t.Errorf("preflight of %v: %d %v", x, c, h)
		}
	}
	for origin, want := range map[string]int{"https://console.test": 400, "https://evil.test": 403} {
		if c, _ := send(http.MethodPost, "/v1/admin/apps/app-1/reports/1:settle", map[string]string{"Origin": origin, "Sec-Fetch-Site": "cross-site", "Content-Type": "application/json", "Authorization": "Bearer " + admin}); c != want {
			t.Errorf("post from %s: %d", origin, c)
		}
	}
}

// TestConsoleOff checks that without console.app there is no such service,
// and that apps without reports take none.
func TestConsoleOff(t *testing.T) {
	t.Parallel()
	e := start(t, settings{})
	ctx := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+e.operator("root", "lark.admin"))
	if _, err := adminv1.NewAdminServiceClient(e.dial()).GetOperator(ctx, &adminv1.GetOperatorRequest{}); err == nil {
		t.Error("served without a console")
	}
	if c, _ := e.ask(e.operator("root", "lark.admin"), http.MethodGet, "operator", nil, nil); c != http.StatusNotFound {
		t.Errorf("HTTP: %d", c)
	}
	// An operator is nobody here, and is refused before any route: see
	// rpc.TokenFirst. A user gets past that, to nothing.
	for token, want := range map[string]int{e.operator("root", "lark.admin"): http.StatusUnauthorized, e.ward.token("alice", "a1"): http.StatusNotFound} {
		if c := e.mcp(token, "tools/list", map[string]any{}, nil); c != want {
			t.Errorf("MCP: %d, want %d", c, want)
		}
	}
	g := e.group("alice", "bob")
	m := e.send("bob", "b1", g.GetConversationId(), "m1", "hi")
	if err := e.call("alice", "a1", chatv1.Command_COMMAND_REPORT_MESSAGES, &chatv1.ReportMessagesRequest{ConversationId: g.GetConversationId(), Seqs: []int64{m.GetSeq()}, Kind: "spam"}, nil); code(err) != "LARK_REPORTS_UNAVAILABLE" {
		t.Errorf("report: %v", err)
	}
}

// TestConsoleGroups looks through an app's groups and changes them, and
// checks that the members' devices hear of each change.
func TestConsoleGroups(t *testing.T) {
	t.Parallel()
	s := withConsole()
	s.extra += "\n[events]\nenabled = true\n"
	e := start(t, s)
	admin, viewer := e.operator("root", "lark.admin"), e.operator("eve", "lark.viewer")
	e.event("user.created", map[string]any{"user": map[string]any{"userId": "alice", "displayName": "Alice"}})
	g := e.group("alice", "bob", "carol")
	var direct chatv1.Conversation
	e.must("alice", "a1", chatv1.Command_COMMAND_CREATE_DIRECT_CONVERSATION, &chatv1.CreateDirectConversationRequest{PeerId: "bob"}, &direct)
	id := g.GetConversationId()
	path := "apps/app-1/groups/" + strconv.FormatInt(id, 10)
	e.send("bob", "b1", id, "m1", "a secret of the group")
	backend, ctx := e.admin(appID, "")
	if _, err := backend.SetConversationAttributes(ctx, &chatv1.SetConversationAttributesRequest{ConversationId: id, Set: map[string]string{"topic": "billing"}}); err != nil {
		t.Fatal(err)
	}
	b := e.backend("console")

	var list adminv1.ListGroupsResponse
	c, body := e.ask(viewer, http.MethodGet, "apps/app-1/groups?namePrefix=te&memberId=bob&ownerId=alice&state=GROUP_STATE_OPEN&pageSize=10", nil, &list)
	if c != 200 || len(list.GetGroups()) != 1 || list.GetGroups()[0].GetConversationId() != id || list.GetGroups()[0].GetMessageCount() != 1 || strings.Contains(body, "secret") {
		t.Fatalf("groups: %d %s", c, body)
	}
	if c, body := e.ask(viewer, http.MethodGet, "apps/none/groups", nil, nil); c != 404 || !strings.Contains(body, "LARK_APP_NOT_FOUND") {
		t.Errorf("another app: %d %s", c, body)
	}
	// Direct conversations are not there, whoever asks.
	for _, token := range []string{viewer, admin} {
		if c, body := e.ask(token, http.MethodGet, "apps/app-1/groups/"+strconv.FormatInt(direct.GetConversationId(), 10), nil, nil); c != 404 {
			t.Errorf("a direct conversation: %d %s", c, body)
		}
		if c, body := e.ask(token, http.MethodGet, "apps/app-1/groups/"+strconv.FormatInt(direct.GetConversationId(), 10)+"/members", nil, nil); c != 404 {
			t.Errorf("its members: %d %s", c, body)
		}
	}

	bob := e.connect("bob", "b1")
	until := time.Now().Add(time.Hour).Round(time.Second)
	if c, body := e.ask(admin, http.MethodPost, path+":setSilence", &adminv1.SetGroupSilenceRequest{SilenceAll: true}, nil); c != 400 || !strings.Contains(body, "reason") {
		t.Errorf("without a reason: %d %s", c, body)
	}
	var detail adminv1.GroupDetail
	if c, body := e.ask(admin, http.MethodPost, path+":setSilence", &adminv1.SetGroupSilenceRequest{SilenceAll: true, Reason: "a flood of spam"}, &detail); c != 200 || detail.GetGroup().GetState() != adminv1.GroupState_GROUP_STATE_SILENCED {
		t.Fatalf("silence: %d %s", c, body)
	}
	f := bob.expect(func(f moorFrame) bool { return isMessage(f, chatv1.SystemEventType_SYSTEM_EVENT_TYPE_SILENCE_CHANGED) })
	var pushed chatv1.MessagePush
	if err := proto.Unmarshal(f.Payload, &pushed); err != nil || pushed.GetMessage().GetSenderId() != "" || pushed.GetMessage().GetSystem().GetActorId() != "" || pushed.GetMessage().GetSeq() == 0 {
		t.Errorf("devices hear %v, %v", &pushed, err)
	}
	var m adminv1.GroupMember
	if c, body := e.ask(admin, http.MethodPost, path+"/members/bob:silence", &adminv1.SetMemberSilenceRequest{Until: timestamppb.New(until), Reason: "insults"}, &m); c != 200 || !m.GetSilenceUntil().AsTime().Equal(until) {
		t.Fatalf("silence bob: %d %s", c, body)
	}
	if n := push(bob, chatv1.Command_COMMAND_CHANGE_NOTICE, &chatv1.ChangeNotice{}); n.GetConversationId() != id {
		t.Errorf("bob's devices hear %v", n)
	}
	if c, _ := e.ask(admin, http.MethodPost, path+"/members/bob:silence", &adminv1.SetMemberSilenceRequest{Reason: "neither"}, nil); c != 400 {
		t.Errorf("neither until nor clear: %d", c)
	}
	if c, body := e.ask(viewer, http.MethodGet, path, nil, &detail); c != 200 || detail.GetSilencedCount() != 1 || detail.GetAttributes()["topic"] != "billing" || detail.GetGroup().GetMemberCount() != 3 {
		t.Errorf("detail: %d %s", c, body)
	}
	eventually(t, "alice's name", func() bool {
		var d adminv1.GroupDetail
		c, _ := e.ask(viewer, http.MethodGet, path, nil, &d)
		return c == 200 && d.GetGroup().GetOwner().GetName() == "Alice"
	})
	var members adminv1.ListGroupMembersResponse
	if c, body := e.ask(viewer, http.MethodGet, path+"/members?pageSize=2", nil, &members); c != 200 || len(members.GetMembers()) != 2 || members.GetNextPageToken() == "" || members.GetMembers()[0].GetRole() != chatv1.Role_ROLE_OWNER {
		t.Fatalf("members: %d %s", c, body)
	}
	if c, body := e.ask(viewer, http.MethodGet, path+"/members?pageSize=2&pageToken="+members.GetNextPageToken(), nil, &members); c != 200 || len(members.GetMembers()) != 1 || members.GetNextPageToken() != "" {
		t.Errorf("more members: %d %s", c, body)
	}

	var user adminv1.User
	if c, body := e.ask(viewer, http.MethodGet, "apps/app-1/users/bob", nil, &user); c != 200 || user.GetGroups().GetValue() != 1 || user.GetDirectConversations().GetValue() != 1 || len(user.GetSilences()) != 1 || strings.Contains(body, "alice") {
		t.Errorf("bob: %d %s", c, body)
	}
	var groups adminv1.ListUserGroupsResponse
	if c, body := e.ask(viewer, http.MethodGet, "apps/app-1/users/bob/groups", nil, &groups); c != 200 || len(groups.GetGroups()) != 1 || groups.GetGroups()[0].GetGroup().GetConversationId() != id || groups.GetGroups()[0].GetSilenceUntil() == nil {
		t.Errorf("bob's groups: %d %s", c, body)
	}

	if c, body := e.ask(admin, http.MethodPost, path+"/members/bob:remove", &adminv1.RemoveGroupMemberRequest{Reason: "insults"}, nil); c != 200 {
		t.Fatalf("remove: %d %s", c, body)
	}
	bob.expect(func(f moorFrame) bool { return isMessage(f, chatv1.SystemEventType_SYSTEM_EVENT_TYPE_REMOVED) })
	if c, body := e.ask(admin, http.MethodPost, path+"/members/bob:remove", &adminv1.RemoveGroupMemberRequest{Reason: "insults"}, nil); c != 404 || !strings.Contains(body, "LARK_MEMBER_NOT_FOUND") {
		t.Errorf("remove again: %d %s", c, body)
	}
	if c, body := e.ask(admin, http.MethodPost, path+":disband", &adminv1.DisbandGroupRequest{Reason: "illegal goods"}, nil); c != 200 {
		t.Fatalf("disband: %d %s", c, body)
	}
	if c, _ := e.ask(viewer, http.MethodGet, path, nil, nil); c != 404 {
		t.Errorf("after disbanding: %d", c)
	}
	// Other backends hear of it, with nobody as the actor.
	eventually(t, "the disbanding", func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return slices.ContainsFunc(b.heard, func(h heard) bool {
			return h.t == event.ConversationDisbanded && h.conversation == id && h.conv != nil && h.conv.ActorID == "" && h.conv.UserID == ""
		})
	})

	var log adminv1.ListAuditEventsResponse
	if c, body := e.ask(viewer, http.MethodGet, "audit?appId=app-1&resourceType=group&resourceId="+strconv.FormatInt(id, 10)+"&pageSize=3", nil, &log); c != 200 || len(log.GetEvents()) != 3 || log.GetNextPageToken() == "" || strings.Contains(body, "secret") {
		t.Fatalf("audit log: %d %s", c, body)
	}
	if x := log.GetEvents()[0]; x.GetAction() != "group.disband" || x.GetActorId() != "root" || x.GetReason() != "illegal goods" || x.GetClientIp() != "127.0.0.1" || x.GetAttributes()["name"] != "Team" {
		t.Errorf("audit event %v", x)
	}
	if c, body := e.ask(viewer, http.MethodGet, "audit?appId=app-1&action=member.silence&actorId=root", nil, &log); c != 200 || len(log.GetEvents()) != 1 || log.GetEvents()[0].GetAttributes()["user"] != "bob" {
		t.Errorf("silences: %d %s", c, body)
	}
	for _, q := range []string{"appId=none", "pageSize=-1", "pageToken=x", "resourceId=1"} {
		if c, body := e.ask(viewer, http.MethodGet, "audit?"+q, nil, nil); c != 400 && c != 404 {
			t.Errorf("audit log with %s: %d %s", q, c, body)
		}
	}
}

// TestReportsEndToEnd reports messages over pier, HTTP and gRPC, and settles
// the reports. It checks at every step that no answer to an operator holds
// what a message says, but that of opening the report, which is recorded and
// holds the reported messages alone.
func TestReportsEndToEnd(t *testing.T) {
	t.Parallel()
	s := withConsole()
	s.extra += "\n[events]\nenabled = true\n"
	s.limits = "report_rate = 4\nreport_window = \"1h\""
	e := start(t, s)
	admin, viewer := e.operator("root", "lark.admin"), e.operator("eve", "lark.viewer")
	g := e.group("alice", "bob", "carol")
	id := g.GetConversationId()
	bad := e.send("bob", "b1", id, "m1", "evidence one")
	unreported := e.send("bob", "b1", id, "m2", "private talk")
	worse := e.send("bob", "b1", id, "m3", "evidence two")
	b := e.backend("reports")

	request := &chatv1.ReportMessagesRequest{ConversationId: id, Seqs: []int64{worse.GetSeq(), bad.GetSeq()}, Kind: "spam", Note: "a note of carol's"}
	var reported, again chatv1.ReportMessagesResponse
	e.must("carol", "c1", chatv1.Command_COMMAND_REPORT_MESSAGES, request, &reported)
	if c, problem := e.api("carol", http.MethodPost, "/v1/conversations/"+strconv.FormatInt(id, 10)+":report", request, &again); c != 200 || !again.GetDuplicate() || again.GetReportId() != reported.GetReportId() || reported.GetDuplicate() {
		t.Fatalf("over HTTP: %d %v %v", c, problem, &again)
	}
	alice := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+e.ward.token("alice", "a1"))
	second, err := e.chat().ReportMessages(alice, &chatv1.ReportMessagesRequest{ConversationId: id, Seqs: []int64{bad.GetSeq()}, Kind: "hate"})
	if err != nil || second.GetDuplicate() {
		t.Fatalf("over gRPC: %v, %v", second, err)
	}
	if err := e.call("carol", "c1", chatv1.Command_COMMAND_REPORT_MESSAGES, &chatv1.ReportMessagesRequest{ConversationId: id, Seqs: []int64{99}, Kind: "spam"}, nil); code(err) != "LARK_MESSAGE_NOT_FOUND" {
		t.Errorf("no such message: %v", err)
	}
	if err := e.call("bob", "b1", chatv1.Command_COMMAND_REPORT_MESSAGES, &chatv1.ReportMessagesRequest{ConversationId: id, Seqs: []int64{bad.GetSeq()}, Kind: "spam"}, nil); code(err) != "LARK_NOT_REPORTABLE" {
		t.Errorf("one's own: %v", err)
	}
	e.must("carol", "c1", chatv1.Command_COMMAND_REPORT_MESSAGES, request, &again)
	if err := e.call("carol", "c1", chatv1.Command_COMMAND_REPORT_MESSAGES, request, nil); code(err) != "LARK_RATE_LIMITED" {
		t.Errorf("too often: %v", err)
	}

	// said fails the test when an answer holds any of what anyone wrote.
	said := func(what, body string) {
		t.Helper()
		for _, words := range []string{"evidence", "private", "a note"} {
			if strings.Contains(body, words) {
				t.Errorf("%s tells what was written: %s", what, body)
			}
		}
	}
	path := "apps/app-1/reports/" + strconv.FormatInt(reported.GetReportId(), 10)
	readable := []string{
		"operator", "apps", "apps/app-1/overview", "apps/app-1/groups", "apps/app-1/groups/" + strconv.FormatInt(id, 10), "apps/app-1/groups/" + strconv.FormatInt(id, 10) + "/members",
		"apps/app-1/reports", path, "apps/app-1/users/bob", "apps/app-1/users/bob/groups", "audit",
	}
	readAll := func() {
		t.Helper()
		for _, token := range []string{viewer, admin} {
			for _, p := range readable {
				c, body := e.ask(token, http.MethodGet, p, nil, nil)
				if c != 200 {
					t.Errorf("%s: %d %s", p, c, body)
				}
				said(p, body)
			}
		}
	}
	readAll()
	var list adminv1.ListReportsResponse
	for query, want := range map[string]int{
		"": 2, "?state=REPORT_STATE_OPEN": 2, "?kind=hate": 1, "?reportedUserId=bob": 2, "?reportedUserId=carol": 0, "?reporterId=carol&state=REPORT_STATE_OPEN&kind=spam": 1,
	} {
		if c, body := e.ask(viewer, http.MethodGet, "apps/app-1/reports"+query, nil, &list); c != 200 || len(list.GetReports()) != want {
			t.Errorf("reports %s: %d %s", query, c, body)
		}
	}
	for order, want := range map[string]int64{"REPORT_ORDER_UNSPECIFIED": second.GetReportId(), "REPORT_ORDER_NEWEST_FIRST": second.GetReportId(), "REPORT_ORDER_OLDEST_FIRST": reported.GetReportId()} {
		if c, body := e.ask(viewer, http.MethodGet, "apps/app-1/reports?pageSize=1&order="+order, nil, &list); c != 200 || len(list.GetReports()) != 1 || list.GetReports()[0].GetReportId() != want || list.GetNextPageToken() == "" {
			t.Errorf("reports in order %q: %d %s", order, c, body)
		}
	}
	if c, _ := e.ask(viewer, http.MethodGet, "apps/app-1/reports?order=7", nil, nil); c != 400 {
		t.Errorf("an unknown order: %d", c)
	}
	if c, body := e.ask(viewer, http.MethodGet, "apps/app-2/reports", nil, &list); c != 200 || len(list.GetReports()) != 0 {
		t.Errorf("reports of app-2: %d %s", c, body)
	}
	if c, _ := e.ask(admin, http.MethodGet, strings.Replace(path, "app-1", "app-2", 1), nil, nil); c != 404 {
		t.Errorf("a report by another app: %d", c)
	}

	// The senders' recall does not take the evidence.
	e.must("bob", "b1", chatv1.Command_COMMAND_RECALL_MESSAGE, &chatv1.RecallMessageRequest{ConversationId: id, Seq: bad.GetSeq()}, nil)
	if c, body := e.ask(viewer, http.MethodPost, path+":openMessages", &adminv1.OpenReportMessagesRequest{}, nil); c != 403 {
		t.Errorf("a viewer opens a report: %d %s", c, body)
	}
	var opened adminv1.OpenReportMessagesResponse
	c, body := e.ask(admin, http.MethodPost, path+":openMessages", &adminv1.OpenReportMessagesRequest{}, &opened)
	if c != 200 || len(opened.GetMessages()) != 2 || opened.GetNote() != "a note of carol's" || opened.GetMessages()[0].GetText() != "evidence one" || !opened.GetMessages()[0].GetRecalled() ||
		opened.GetMessages()[1].GetText() != "evidence two" || opened.GetMessages()[1].GetRecalled() || opened.GetMessages()[0].GetSender().GetUserId() != "bob" || strings.Contains(body, "private") {
		t.Errorf("opened: %d %s", c, body)
	}
	var log adminv1.ListAuditEventsResponse
	if c, body := e.ask(viewer, http.MethodGet, "audit?action=report.open", nil, &log); c != 200 || len(log.GetEvents()) != 1 || log.GetEvents()[0].GetResourceId() != strconv.FormatInt(reported.GetReportId(), 10) {
		t.Errorf("who opened it: %d %s", c, body)
	}

	// What was not reported cannot be recalled through a report.
	if c, body := e.ask(admin, http.MethodPost, path+"/messages/"+strconv.FormatInt(unreported.GetSeq(), 10)+":recall", &adminv1.RecallReportedMessageRequest{Reason: "why"}, nil); c != 404 {
		t.Errorf("recall another message: %d %s", c, body)
	}
	device := e.connect("carol", "c2")
	until := time.Now().Add(time.Hour)
	settle := &adminv1.SettleReportRequest{Recall: true, SilenceUserIds: []string{"bob"}, SilenceUntil: timestamppb.New(until), Reason: "selling fakes"}
	var report adminv1.Report
	c, body = e.ask(admin, http.MethodPost, path+":settle", settle, &report)
	said("settling", body)
	if c != 200 || report.GetState() != adminv1.ReportState_REPORT_STATE_UPHELD || report.GetRecalledCount() != 1 || report.GetSettledBy() != "root" || !report.GetMessagesAvailable() ||
		report.GetReportedUsers()[0].GetSilenceUntil() == nil || report.GetMessagesExpireTime().AsTime().Sub(report.GetSettleTime().AsTime()) != 90*24*time.Hour {
		t.Fatalf("settle: %d %s", c, body)
	}
	recall := device.expect(func(f moorFrame) bool {
		var p chatv1.MessagePush
		return f.Kind == pushKind && f.Command == uint32(chatv1.Command_COMMAND_MESSAGE_PUSH) && proto.Unmarshal(f.Payload, &p) == nil && p.GetMessage().GetKind() == chatv1.MessageKind_MESSAGE_KIND_RECALL
	})
	var pushed chatv1.MessagePush
	if err := proto.Unmarshal(recall.Payload, &pushed); err != nil || pushed.GetMessage().GetTargetSeq() != worse.GetSeq() || pushed.GetMessage().GetSenderId() != "" {
		t.Errorf("devices hear %v, %v", &pushed, err)
	}
	if err := e.call("bob", "b1", chatv1.Command_COMMAND_SEND_MESSAGE, &chatv1.SendMessageRequest{ConversationId: id, ClientMsgId: "m9", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "x"}, nil); code(err) != "LARK_MEMBER_SILENCED" {
		t.Errorf("bob speaks: %v", err)
	}
	if c, body := e.ask(admin, http.MethodPost, path+":settle", settle, nil); c != 400 || !strings.Contains(body, "LARK_REPORT_SETTLED") {
		t.Errorf("settle twice: %d %s", c, body)
	}
	if c, _ := e.ask(admin, http.MethodPost, "apps/app-1/reports/"+strconv.FormatInt(second.GetReportId(), 10)+":settle", &adminv1.SettleReportRequest{Dismiss: true, Reason: "settled with the other"}, &report); c != 200 || report.GetState() != adminv1.ReportState_REPORT_STATE_DISMISSED {
		t.Errorf("dismiss: %d %v", c, &report)
	}
	readAll()

	eventually(t, "the events of the reports", func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		n := 0
		for _, h := range b.heard {
			if h.report != nil {
				n++
			}
		}
		return n == 4
	})
	b.mu.Lock()
	for _, h := range b.heard {
		if h.report != nil && h.report.ReportID == reported.GetReportId() && h.t == event.ReportSettled &&
			(h.report.Outcome != event.Upheld || h.report.RecalledCount != 1 || !slices.Equal(h.report.SilencedIDs, []string{"bob"}) || h.report.UserID != "") {
			t.Errorf("settled event %+v", h.report)
		}
	}
	b.mu.Unlock()

	// ward deletes the reported user: what is left of them goes.
	e.event("user.deleted", map[string]any{"user": map[string]any{"userId": "bob"}})
	eventually(t, "bob's reports", func() bool {
		var o adminv1.OpenReportMessagesResponse
		c, _ := e.ask(admin, http.MethodPost, path+":openMessages", &adminv1.OpenReportMessagesRequest{}, &o)
		var r adminv1.Report
		e.ask(viewer, http.MethodGet, path, nil, &r)
		return c == 200 && len(o.GetMessages()) == 0 && len(r.GetReportedUsers()) == 0
	})
	if logs := e.log.String(); strings.Contains(logs, "evidence") || strings.Contains(logs, "a note of") {
		t.Error("lark's log tells what was reported")
	}
}

// TestOverview reads an overview of the last 30 days. Counting the messages,
// which lark does every minute, has a test of its own in the console package.
func TestOverview(t *testing.T) {
	t.Parallel()
	e := start(t, withConsole())
	viewer := e.operator("eve", "lark.viewer")
	g := e.group("alice", "bob")
	e.send("bob", "b1", g.GetConversationId(), "m1", "hi")
	var o adminv1.Overview
	if c, body := e.ask(viewer, http.MethodGet, "apps/app-1/overview", nil, &o); c != 200 || o.GetGroups().GetValue() != 1 || o.GetOpenReports().GetValue() != 0 || len(o.GetMessages()) != 30 ||
		o.GetMessages()[29].GetDay() != time.Now().UTC().Format(time.DateOnly) {
		t.Fatalf("overview: %d %s", c, body)
	}
}
