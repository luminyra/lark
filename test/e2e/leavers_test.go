//go:build integration

package e2e

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/lark/internal/lark"
	"github.com/luminyra/ward/sdk/go/leavers"
)

// wardOf answers as ward's HTTP side does: key is of app, and only here is
// still there.
func wardOf(t *testing.T, app, key, here string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth2/revoke", func(w http.ResponseWriter, r *http.Request) {
		if r.PostFormValue("client_id") != app || r.PostFormValue("client_secret") != key {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"invalid_client"}`))
		}
	})
	mux.HandleFunc("GET /v1/{kind}/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") != here {
			w.WriteHeader(http.StatusNotFound)
			reason := map[string]string{"users": "USER_NOT_FOUND", "machines": "MACHINE_NOT_FOUND"}[r.PathValue("kind")]
			_, _ = fmt.Fprintf(w, `{"details":[{"reason":%q,"domain":"ward.luminyra.dev"}]}`, reason)
		}
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

// atWard returns the path of the configuration in from, with ward's keys, and
// so ward, at url.
func atWard(t *testing.T, from, url, more string) string {
	t.Helper()
	raw, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	text := regexp.MustCompile(`jwks_url = "[^"]*"`).ReplaceAllLiteralString(string(raw), `jwks_url = "`+url+`/.well-known/jwks.json"`)
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(text+more), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func wardID(n int) string { return fmt.Sprintf("0193c3b0-0000-7000-8000-%012d", n) }

// ward deleted a user and a machine without lark hearing of it, and an
// operator takes them out of their conversations while lark runs. The members
// who stay are told, as when somebody leaves.
func TestDeleteUsers(t *testing.T) {
	t.Parallel()
	here, gone, agent := wardID(1), wardID(2), "machine_"+wardID(3)
	ward := wardOf(t, appID, secretKey, here)
	// The replica that serves sends what the command staged at its next poll.
	e := start(t, settings{deliveryInterval: "200ms"})
	g := e.group(here, gone, agent, "helper")
	members := func() []string {
		t.Helper()
		var list chatv1.ListMembersResponse
		e.must(here, "s1", chatv1.Command_COMMAND_LIST_MEMBERS, &chatv1.ListMembersRequest{ConversationId: g.GetConversationId()}, &list)
		var ids []string
		for _, m := range list.GetMembers() {
			ids = append(ids, m.GetUserId())
		}
		slices.Sort(ids)
		return ids
	}
	config := atWard(t, e.config, ward.URL, "")
	run := func(vars map[string]string, args ...string) (string, error) {
		var out strings.Builder
		err := lark.DeleteUsers(t.Context(), append(args, "-config", config), lark.Options{
			Log: e.log, Lookup: func(name string) (string, bool) { v, ok := vars[name]; return v, ok },
		}, &out)
		return out.String(), err
	}

	out, err := run(nil, appID)
	if err != nil || !strings.Contains(out, gone+"  deleted at ward") || !strings.Contains(out, "would delete 1 membership") ||
		!strings.Contains(out, "Total: 2 to delete, 1 still at ward, 1 not IDs of ward's.") || len(members()) != 4 {
		t.Fatalf("looking: %v, members %v\n%s", err, members(), out)
	}
	phone := e.connect(here, "s1")
	if out, err = run(nil, appID, gone, "-yes"); err != nil || !strings.Contains(out, "Total: 1 deleted") || !slices.Equal(members(), []string{here, "helper", agent}) {
		t.Fatalf("one: %v, members %v\n%s", err, members(), out)
	}
	var conv chatv1.Conversation
	e.must(here, "s1", chatv1.Command_COMMAND_GET_CONVERSATION, &chatv1.GetConversationRequest{ConversationId: g.GetConversationId()}, &conv)
	if sys := phone.message(conv.GetMaxSeq()).GetMessage().GetSystem(); sys.GetType() != chatv1.SystemEventType_SYSTEM_EVENT_TYPE_LEFT {
		t.Errorf("the members heard %v", sys)
	}
	// Replicas with nodes of their own leave the command its own.
	if out, err = run(map[string]string{"LARK_IDS_NODE": "1023"}, appID, "-yes"); err == nil || len(members()) != 3 {
		t.Fatalf("a replica's node: accepted\n%s", out)
	}
	if out, err = run(map[string]string{"LARK_IDS_NODE": "1"}, appID, "-yes"); err != nil || !strings.Contains(out, "Total: 1 deleted, 1 still at ward") || !slices.Equal(members(), []string{here, "helper"}) {
		t.Fatalf("the rest: %v, members %v\n%s", err, members(), out)
	}
	for _, args := range [][]string{{"app-2"}, {"nobodys"}, {}} {
		if out, err := run(nil, args...); err == nil {
			t.Errorf("%v: accepted\n%s", args, out)
		}
	}
	ward.Close()
	if _, err := run(nil, appID, "-yes"); !errors.Is(err, leavers.ErrUnsettled) || strings.Contains(err.Error(), secretKey) {
		t.Errorf("ward is away: %v", err)
	}
}
