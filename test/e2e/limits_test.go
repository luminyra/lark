//go:build integration

package e2e

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"google.golang.org/protobuf/proto"
)

// frame is the most that a WebSocket connection of pier carries.
const frame = 64 << 10

// TestLongMessages reads what does not fit into one answer, page by page,
// without a gap and to the end.
func TestLongMessages(t *testing.T) {
	t.Parallel()
	e := start(t, settings{})
	g := e.group("ada", "bob").GetConversationId()
	for i := range 12 {
		e.send("ada", "sid-a", g, fmt.Sprint("m", i), strings.Repeat("x", 16000))
	}
	for _, backward := range []bool{false, true} {
		in := &chatv1.PullMessagesRequest{ConversationId: g, FromSeq: 1, Limit: 100}
		if backward {
			in.FromSeq, in.Direction = 0, chatv1.Direction_DIRECTION_BACKWARD
		}
		var seqs []int64
		for pages := 0; ; pages++ {
			var out chatv1.PullMessagesResponse
			e.must("bob", "sid-b", chatv1.Command_COMMAND_PULL_MESSAGES, in, &out)
			if n := proto.Size(&out); n > frame || len(out.GetMessages()) == 0 || pages > 12 {
				t.Fatalf("page %d: %d bytes, %d messages", pages, n, len(out.GetMessages()))
			}
			for _, m := range out.GetMessages() {
				seqs = append(seqs, m.GetSeq())
			}
			if !out.GetHasMore() {
				break
			}
			if in.FromSeq = seqs[len(seqs)-1] + 1; backward {
				in.FromSeq -= 2
			}
		}
		if backward {
			slices.Reverse(seqs)
		}
		for i, seq := range seqs {
			if len(seqs) != 13 || seq != int64(i+1) { // the group's making, and 12
				t.Fatalf("backward %v: %v", backward, seqs)
			}
		}
	}
	// The API over HTTP pages alike.
	var out chatv1.PullMessagesResponse
	if status, problem := e.api("bob", http.MethodGet, fmt.Sprintf("/v1/conversations/%d/messages?fromSeq=1&limit=200", g), nil, &out); status != 200 || !out.GetHasMore() || proto.Size(&out) > frame {
		t.Fatal(status, problem, len(out.GetMessages()))
	}
}

// TestManyConversations lists and syncs groups with long names.
func TestManyConversations(t *testing.T) {
	t.Parallel()
	const groups = 120
	e := start(t, settings{})
	var first chatv1.SyncResponse
	e.must("bob", "sid-b", chatv1.Command_COMMAND_SYNC, &chatv1.SyncRequest{}, &first)
	want := map[int64]bool{}
	admin, ctx := e.admin(appID, "") // the app's backend, which may make as many as it likes
	for i := range groups {
		made, err := admin.CreateGroup(ctx, &chatv1.AdminServiceCreateGroupRequest{
			OwnerId: "ada", MemberIds: []string{"bob"}, Name: fmt.Sprintf("%03d%s", i, strings.Repeat("群", 60)),
			Attributes: map[string]string{"a": strings.Repeat("z", 200)},
		})
		if err != nil {
			t.Fatal(i, err)
		}
		id := made.GetConversation().GetConversationId()
		want[id] = true
		e.send("ada", "sid-a", id, "m", strings.Repeat("字", 300))
	}
	got := map[int64]bool{}
	in := &chatv1.ListConversationsRequest{PageSize: 200, IncludeSummary: true}
	pages := 0
	for ; ; pages++ {
		var out chatv1.ListConversationsResponse
		e.must("bob", "sid-b", chatv1.Command_COMMAND_LIST_CONVERSATIONS, in, &out)
		if n := proto.Size(&out); n > frame || pages > groups {
			t.Fatalf("page %d: %d bytes", pages, n)
		}
		for _, c := range out.GetConversations() {
			if got[c.GetConversationId()] {
				t.Fatal("twice")
			}
			got[c.GetConversationId()] = true
		}
		if in.PageToken = out.GetNextPageToken(); in.PageToken == "" {
			break
		}
	}
	if len(got) != groups || pages == 0 {
		t.Fatalf("%d groups on %d pages", len(got), pages+1)
	}
	joined, active := map[int64]bool{}, map[int64]bool{}
	cursor := first.GetCursor()
	for pages = 0; ; pages++ {
		var out chatv1.SyncResponse
		e.must("bob", "sid-b", chatv1.Command_COMMAND_SYNC, &chatv1.SyncRequest{Cursor: cursor, Limit: 500}, &out)
		if n := proto.Size(&out); n > frame || pages > 2*groups {
			t.Fatalf("sync %d: %d bytes", pages, n)
		}
		for _, c := range out.GetChanges() {
			joined[c.GetConversationId()] = true
		}
		for _, c := range out.GetConversations() {
			active[c.GetConversationId()] = true
		}
		if cursor = out.GetCursor(); !out.GetHasMore() {
			break
		}
	}
	for id := range want {
		if !joined[id] || !active[id] {
			t.Fatalf("a sync over %d pages misses %d: joined %v, active %v", pages+1, id, joined[id], active[id])
		}
	}
	if pages == 0 {
		t.Fatal("all fit: the test shows nothing")
	}
}

// TestStreamsPage lists streams whose texts do not fit together.
func TestStreamsPage(t *testing.T) {
	t.Parallel()
	e := start(t, settings{})
	g := e.group("ada", "bob", "cid").GetConversationId()
	want := map[int64]bool{}
	for _, user := range []string{"ada", "bob", "cid"} {
		for i := range 3 {
			var s chatv1.StartStreamResponse
			e.must(user, "sid-"+user, chatv1.Command_COMMAND_START_STREAM, &chatv1.StartStreamRequest{ConversationId: g, ClientMsgId: fmt.Sprint(i)}, &s)
			e.must(user, "sid-"+user, chatv1.Command_COMMAND_APPEND_STREAM, &chatv1.AppendStreamRequest{ConversationId: g, StreamId: s.GetStream().GetStreamId(), Text: strings.Repeat("y", 15000)}, &chatv1.AppendStreamResponse{})
			want[s.GetStream().GetStreamId()] = true
		}
	}
	in, pages := &chatv1.ListStreamsRequest{ConversationId: g}, 0
	for ; ; pages++ {
		var out chatv1.ListStreamsResponse
		e.must("ada", "sid-x", chatv1.Command_COMMAND_LIST_STREAMS, in, &out)
		if n := proto.Size(&out); n > frame || pages > 9 {
			t.Fatalf("page %d: %d bytes", pages, n)
		}
		for _, s := range out.GetStreams() {
			delete(want, s.GetStreamId())
		}
		if in.PageToken = out.GetNextPageToken(); in.PageToken == "" {
			break
		}
	}
	if len(want) != 0 || pages == 0 {
		t.Fatalf("%d streams missing after %d pages", len(want), pages+1)
	}
}

// TestGroupRates bounds the groups that a user makes, and whom they add.
func TestGroupRates(t *testing.T) {
	t.Parallel()
	e := start(t, settings{maxMembers: 500})
	create := func(user string, members ...string) (int, map[string]any) {
		return e.api(user, http.MethodPost, "/v1/conversations:group", &chatv1.CreateGroupRequest{Name: "g", MemberIds: members}, nil)
	}
	for i := range 10 {
		if status, problem := create("ada", "bob"); status != 200 {
			t.Fatal(i, status, problem)
		}
	}
	if status, problem := create("ada", "bob"); status != http.StatusTooManyRequests || problem["reason"] != "LARK_RATE_LIMITED" && problem["code"] == nil {
		t.Fatal("an eleventh group:", status, problem)
	}
	// What is refused counts for nothing, and neither does the retry of a
	// group that is there.
	for range 12 {
		if status, problem := e.api("cid", http.MethodPost, "/v1/conversations:group", &chatv1.CreateGroupRequest{Name: "g", ClientGroupId: "once"}, nil); status != 200 {
			t.Fatal("a retry:", status, problem)
		}
	}
	// 200 people in ten minutes, however they are added.
	crowd := func(from, n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprint("p", from+i)
		}
		return out
	}
	var g chatv1.Conversation
	if status, problem := e.api("dan", http.MethodPost, "/v1/conversations:group", &chatv1.CreateGroupRequest{Name: "g", MemberIds: crowd(0, 150)}, &g); status != 200 {
		t.Fatal(status, problem)
	}
	add := func(users []string) int {
		status, _ := e.api("dan", http.MethodPost, fmt.Sprintf("/v1/conversations/%d/members", g.GetConversationId()), &chatv1.AddMembersRequest{UserIds: users}, nil)
		return status
	}
	if a, b, c, d := add(crowd(150, 51)), add(crowd(0, 150)), add(crowd(150, 50)), add(crowd(200, 1)); a != 429 || b != 200 || c != 200 || d != 429 {
		t.Fatal(a, b, c, d)
	}
	if status, problem := create("bob", "ada"); status != 200 {
		t.Fatal("another user:", status, problem)
	}
}

// TestNobodysBody sends a body without an end: who has no token hears so at
// once, and the connection ends.
func TestNobodysBody(t *testing.T) {
	t.Parallel()
	e := start(t, settings{})
	send := func(authorization string) (*bufio.Reader, time.Time) {
		c, err := new(net.Dialer).DialContext(t.Context(), "tcp", e.addrs["http"].String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		_ = c.SetDeadline(time.Now().Add(25 * time.Second))
		_, _ = fmt.Fprintf(c, "POST /v1/conversations:group HTTP/1.1\r\nHost: lark\r\nContent-Type: application/json\r\n%sContent-Length: 1000\r\n\r\n{", authorization)
		return bufio.NewReader(c), time.Now()
	}
	for _, authorization := range []string{"", "Authorization: Bearer junk\r\n", "Identity-Subject: ada\r\nIdentity-Signature: t=1,v1=00\r\n"} {
		r, t0 := send(authorization)
		resp, err := http.ReadResponse(r, nil)
		if err != nil || resp.StatusCode != http.StatusUnauthorized || time.Since(t0) > 2*time.Second || !resp.Close {
			t.Fatalf("%q: %v %v after %s", authorization, resp, err, time.Since(t0))
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if _, err := r.ReadByte(); err == nil || errors.Is(err, os.ErrDeadlineExceeded) || time.Since(t0) > 2*time.Second {
			t.Fatalf("the connection goes on: %v after %s", err, time.Since(t0))
		}
	}
	// Who has a token gets the time that a body may take, and no more.
	r, t0 := send("Authorization: Bearer " + e.ward.token("ada", "sid-1") + "\r\n")
	resp, err := http.ReadResponse(r, nil)
	if took := time.Since(t0); err != nil || resp.StatusCode < 400 || took < 8*time.Second || took > 13*time.Second {
		t.Fatalf("a slow body: %v %v after %s", resp, err, took)
	}
	_ = resp.Body.Close()
}

// TestEndedSession refuses the token of a session that ward ended, over HTTP
// and from pier.
func TestEndedSession(t *testing.T) {
	t.Parallel()
	e := start(t, settings{})
	list := func(user string) int {
		status, _ := e.api(user, http.MethodGet, "/v1/conversations", nil, nil)
		return status
	}
	if a, b := list("ada"), list("bob"); a != 200 || b != 200 {
		t.Fatal(a, b)
	}
	e.event("session.ended", map[string]any{"userId": "ada", "sessionId": "web-ada", "reason": "revoked"})
	e.event("user.updated", map[string]any{"user": map[string]any{"userId": "bob", "disabled": true}})
	eventually(t, "both are out", func() bool { return list("ada") == http.StatusUnauthorized && list("bob") == http.StatusUnauthorized })
	if err := e.call("ada", "sid-new", chatv1.Command_COMMAND_LIST_CONVERSATIONS, &chatv1.ListConversationsRequest{}, &chatv1.ListConversationsResponse{}); err != nil {
		t.Fatal("ada in another session:", err)
	}
	if err := e.call("bob", "sid-b", chatv1.Command_COMMAND_LIST_CONVERSATIONS, &chatv1.ListConversationsRequest{}, &chatv1.ListConversationsResponse{}); err == nil {
		t.Fatal("bob, disabled, over pier")
	}
}
