//go:build integration

package e2e

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	adminv1 "github.com/luminyra/lark/api/gen/go/lark/admin/v1"
	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
)

// toolResult is what a tool answers a model.
type toolResult struct {
	Text    string
	IsError bool
}

// mcp asks the console's MCP endpoint and decodes the result of the request
// into out.
func (e *env) mcp(token, method string, params, out any) int {
	e.t.Helper()
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		e.t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(e.t.Context(), http.MethodPost, "http://"+e.addrs["http"].String()+"/console/mcp", bytes.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "claude-code/2.0")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode
	}
	answer := struct {
		Result any             `json:"result"`
		Error  json.RawMessage `json:"error"`
	}{Result: out}
	if err := json.NewDecoder(resp.Body).Decode(&answer); err != nil || answer.Error != nil {
		e.t.Fatalf("%s: %v %s", method, err, answer.Error)
	}
	return resp.StatusCode
}

// tool calls a tool of the console as the holder of token.
func (e *env) tool(token, name string, args any) toolResult {
	e.t.Helper()
	var r struct {
		Content []struct{ Text string }
		IsError bool
	}
	if code := e.mcp(token, "tools/call", map[string]any{"name": name, "arguments": args}, &r); code != http.StatusOK || len(r.Content) != 1 {
		e.t.Fatalf("%s: %d %+v", name, code, r)
	}
	return toolResult{r.Content[0].Text, r.IsError}
}

// TestConsoleMCP does with tools what an operator does in the console.
func TestConsoleMCP(t *testing.T) {
	e := start(t, withConsole())
	for who, token := range map[string]string{"no one": "", "an app's backend": e.adminKeys[appID], "a user": e.ward.token("root", "s"), "nonsense": "x.y.z"} {
		if code := e.mcp(token, "tools/list", map[string]any{}, nil); code != http.StatusUnauthorized {
			t.Errorf("tools/list as %s: %d", who, code)
		}
	}
	admin, viewer, setter, nobody := e.operator("root", "lark.admin"), e.operator("eve", "lark.viewer"), e.operator("sam", "lark.settings"), e.operator("mallory")
	var list struct {
		Tools []struct{ Name string }
	}
	if code := e.mcp(nobody, "tools/list", map[string]any{}, &list); code != http.StatusOK || len(list.Tools) != len(adminv1.AdminService_ServiceDesc.Methods) {
		t.Errorf("tools: %d %+v", code, list)
	}

	g := e.group("alice", "bob")
	id := strconv.FormatInt(g.GetConversationId(), 10)
	said := e.send("bob", "b1", g.GetConversationId(), "m1", "evidence")
	group := map[string]any{"appId": appID, "conversationId": id}
	if r := e.tool(viewer, "get_group", group); r.IsError || !strings.Contains(r.Text, `"Team"`) || strings.Contains(r.Text, "evidence") {
		t.Errorf("read: %+v", r)
	}
	if r := e.tool(viewer, "list_groups", map[string]any{"appId": appID, "memberId": "bob", "state": "GROUP_STATE_OPEN", "pageSize": 1}); r.IsError || !strings.Contains(r.Text, id) {
		t.Errorf("list: %+v", r)
	}
	silence := map[string]any{"appId": appID, "conversationId": id, "silenceAll": true, "reason": "a flood of spam"}
	for _, x := range []struct {
		token, name string
		args        any
	}{{nobody, "list_apps", map[string]any{}}, {viewer, "set_group_silence", silence}, {setter, "set_group_silence", silence}, {admin, "create_app_key", map[string]any{"appId": appID, "name": "x"}}} {
		if r := e.tool(x.token, x.name, x.args); !r.IsError || !strings.Contains(r.Text, "LARK_FORBIDDEN") {
			t.Errorf("%s without the role: %+v", x.name, r)
		}
	}
	// What lark says of a mistake reaches the model.
	if r := e.tool(admin, "get_group", map[string]any{"appId": appID, "conversationId": "1"}); !r.IsError || !strings.Contains(r.Text, "LARK_CONVERSATION_NOT_FOUND") {
		t.Errorf("unknown group: %+v", r)
	}

	if r := e.tool(admin, "set_group_silence", silence); r.IsError || !strings.Contains(r.Text, "GROUP_STATE_SILENCED") {
		t.Errorf("silence: %+v", r)
	}
	var reported chatv1.ReportMessagesResponse
	e.must("alice", "a1", chatv1.Command_COMMAND_REPORT_MESSAGES, &chatv1.ReportMessagesRequest{ConversationId: g.GetConversationId(), Seqs: []int64{said.GetSeq()}, Kind: "spam"}, &reported)
	report := map[string]any{"appId": appID, "reportId": strconv.FormatInt(reported.GetReportId(), 10)}
	if r := e.tool(admin, "open_report_messages", report); r.IsError || !strings.Contains(r.Text, "evidence") {
		t.Errorf("open: %+v", r)
	}
	r := e.tool(setter, "create_app_key", map[string]any{"appId": appID, "name": "made by an AI"})
	var made struct {
		Key    struct{ KeyID string }
		Secret string
	}
	if err := json.Unmarshal([]byte(r.Text), &made); err != nil || r.IsError || !strings.HasPrefix(made.Secret, "lark_") {
		t.Fatalf("create: %v, error %v", err, r.IsError)
	}
	if r := e.tool(setter, "revoke_app_key", map[string]any{"appId": appID, "keyId": made.Key.KeyID}); r.IsError {
		t.Errorf("revoke: %+v", r)
	}
	if c, body := e.ask(admin, http.MethodPost, "apps/app-1/groups/"+id+":setSilence", &adminv1.SetGroupSilenceRequest{Reason: "by hand"}, nil); c != http.StatusOK {
		t.Fatalf("by hand: %d %s", c, body)
	}

	rows, err := e.db.QueryContext(t.Context(), "SELECT action, actor_id, client_ip, user_agent FROM lark_audit WHERE actor_id IN ('root', 'sam') ORDER BY recorded_at, id")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var log []string
	for rows.Next() {
		var action, actor, ip, agent string
		if err := rows.Scan(&action, &actor, &ip, &agent); err != nil {
			t.Fatal(err)
		}
		log = append(log, strings.Join([]string{action, actor, ip, agent}, "|"))
	}
	want := []string{
		"group.silence|root|127.0.0.1|mcp claude-code/2.0", "report.open|root|127.0.0.1|mcp claude-code/2.0",
		"key.create|sam|127.0.0.1|mcp claude-code/2.0", "key.revoke|sam|127.0.0.1|mcp claude-code/2.0", "group.unsilence|root|127.0.0.1|",
	}
	if err := rows.Err(); err != nil || !slices.Equal(log, want) {
		t.Errorf("audit log: %q, %v", log, err)
	}
	if out := e.log.String(); strings.Contains(out, made.Secret) || strings.Contains(out, "evidence") {
		t.Error("the log has a key or a message")
	}
}
