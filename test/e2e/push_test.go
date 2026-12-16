//go:build integration

package e2e

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/beam"
	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	targets "github.com/luminyra/lark/internal/adapter/ward"
	memonats "github.com/luminyra/memo/nats"
	"github.com/luminyra/trans/rpc"
	wardsdk "github.com/luminyra/ward/sdk"
)

// tokens collects the tokens of the next n sends.
func (p *pusher) tokens(t testing.TB, n int) []string {
	t.Helper()
	var out []string
	for range n {
		s := p.next(t)
		out = append(out, s.Provider+":"+s.Token)
	}
	slices.Sort(out)
	return out
}

func TestOfflinePush(t *testing.T) {
	e := start(t, settings{})
	e.ward.setTargets("bob",
		target("b1", "apns", "tok-b1", "production"),
		target("b2", "fcm", "tok-b2", ""),
		target("b1", "apns_voip", "voip-b1", "production"),
		target("b3", "apns", "tok-b3", "sandbox"),
	)
	e.ward.setTargets("carol", target("c1", "fcm", "tok-c1", ""))
	g := e.group("alice", "bob", "carol")
	if status, _ := e.api("carol", http.MethodPost, fmt.Sprintf("/v1/conversations/%d:setMuted", g.GetConversationId()), &chatv1.SetMutedRequest{Muted: true}, nil); status != http.StatusOK {
		t.Fatal("mute")
	}

	// Nobody is connected: every token but the VoIP one, of the members
	// who did not mute, and not the sender.
	e.send("alice", "a1", g.GetConversationId(), "m1", "lunch?")
	got := e.push.tokens(t, 3)
	if !slices.Equal(got, []string{"apns:tok-b1", "apns_sandbox:tok-b3", "fcm:tok-b2"}) {
		t.Fatalf("sent to %v", got)
	}
	e.push.none(t, 200*time.Millisecond)
	e.push.mu.Lock()
	n := e.push.sent[0].Notification
	e.push.mu.Unlock()
	if n.Title != "Team" || n.Body != "alice: lunch?" || n.Badge == nil || *n.Badge != 1 || n.Collapse != fmt.Sprintf("c%d", g.GetConversationId()) || n.Data["seq"] != "2" {
		t.Fatalf("notification %+v", n)
	}

	// A session in the foreground gets the frame instead; one in the
	// background gets both.
	b1 := e.connect("bob", "b1")
	e.send("alice", "a1", g.GetConversationId(), "m2", "noon?")
	if got := e.push.tokens(t, 2); !slices.Equal(got, []string{"apns_sandbox:tok-b3", "fcm:tok-b2"}) {
		t.Fatalf("with b1 online: %v", got)
	}
	b1.message(3)
	b1.background(true)
	eventually(t, "background route", func() bool {
		routes, _ := e.node.Router().Locator.Lookup(t.Context(), appID+":bob")
		return len(routes) == 1 && routes[0].Background
	})
	e.send("alice", "a1", g.GetConversationId(), "m3", "12:30?")
	if got := e.push.tokens(t, 3); !slices.Equal(got, []string{"apns:tok-b1", "apns_sandbox:tok-b3", "fcm:tok-b2"}) {
		t.Fatalf("with b1 in the background: %v", got)
	}
	b1.message(4)
	if *e.push.sent[len(e.push.sent)-1].Notification.Badge != 3 {
		t.Errorf("badge %d", *e.push.sent[len(e.push.sent)-1].Notification.Badge)
	}

	// A token its service refuses is reported to ward and dropped.
	e.push.mu.Lock()
	e.push.statuses["tok-b2"] = []beam.Status{beam.Unregistered}
	e.push.mu.Unlock()
	e.send("alice", "a1", g.GetConversationId(), "m4", "?")
	e.push.tokens(t, 3)
	eventually(t, "unregistered at ward", func() bool { return slices.Contains(e.ward.unregisteredTokens(), "fcm:tok-b2") })

	// A temporary failure is sent again later, to that token alone.
	e.push.mu.Lock()
	e.push.statuses["tok-b1"] = []beam.Status{beam.Retryable}
	e.push.mu.Unlock()
	e.send("alice", "a1", g.GetConversationId(), "m5", "!")
	e.push.tokens(t, 3)
	select {
	case s := <-e.push.notify:
		if s.Token != "tok-b1" || s.Notification.Body != "alice: !" {
			t.Fatalf("retry %+v", s)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("no retry")
	}
}

func TestPushTextsAndNames(t *testing.T) {
	e := start(t, settings{})
	e.ward.setTargets("bob", target("b1", "fcm", "tok-b1", ""))
	if status := e.webhook("user.updated", map[string]any{"user": map[string]any{"userId": "alice", "displayName": "Alice A."}}); status != http.StatusNoContent {
		t.Fatalf("webhook: %d", status)
	}
	var c chatv1.SendMessageResponse
	e.must("alice", "a1", chatv1.Command_COMMAND_SEND_MESSAGE, &chatv1.SendMessageRequest{
		PeerId: "bob", ClientMsgId: "img", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "hey",
	}, &c)
	if s := e.push.next(t); s.Notification.Title != "Alice A." || s.Notification.Body != "hey" {
		t.Fatalf("direct notification %+v", s.Notification)
	}
	var custom chatv1.SendMessageResponse
	e.must("alice", "a1", chatv1.Command_COMMAND_SEND_MESSAGE, &chatv1.SendMessageRequest{
		ConversationId: c.GetMessage().GetConversationId(), ClientMsgId: "c1", Kind: chatv1.MessageKind_MESSAGE_KIND_CUSTOM,
		Custom: &chatv1.Custom{Type: "location", Data: []byte(`{"lat":1}`)},
	}, &custom)
	if s := e.push.next(t); s.Notification.Body != "[Message]" {
		t.Fatalf("custom notification %+v", s.Notification)
	}
}

func TestWebhooks(t *testing.T) {
	e := start(t, settings{})
	e.ward.setTargets("bob", target("b1", "fcm", "old", ""))
	g := e.group("alice", "bob", "carol")
	e.send("alice", "a1", g.GetConversationId(), "m1", "one")
	if s := e.push.next(t); s.Token != "old" {
		t.Fatalf("first push to %s", s.Token)
	}
	e.push.none(t, 100*time.Millisecond)

	// The cache keeps bob's tokens until a session of his ends.
	e.ward.setTargets("bob", target("b2", "fcm", "new", ""))
	e.send("alice", "a1", g.GetConversationId(), "m2", "two")
	if s := e.push.next(t); s.Token != "old" {
		t.Fatalf("cached push to %s", s.Token)
	}
	if status := e.webhook("session.ended", map[string]any{"userId": "bob", "sessionId": "b1", "reason": "logout"}); status != http.StatusNoContent {
		t.Fatalf("session.ended: %d", status)
	}
	e.send("alice", "a1", g.GetConversationId(), "m3", "three")
	if s := e.push.next(t); s.Token != "new" {
		t.Fatalf("push after session.ended to %s", s.Token)
	}

	// So does a change of a session's push tokens.
	e.ward.setTargets("bob", target("b2", "fcm", "newer", ""))
	if status := e.webhook("session.push_tokens_changed", map[string]any{"userId": "bob", "sessionId": "b2", "providers": []string{"fcm"}}); status != http.StatusNoContent {
		t.Fatalf("session.push_tokens_changed: %d", status)
	}
	e.send("alice", "a1", g.GetConversationId(), "m4", "four")
	if s := e.push.next(t); s.Token != "newer" {
		t.Fatalf("push after session.push_tokens_changed to %s", s.Token)
	}

	// A deleted user leaves their conversations.
	if status := e.webhook("user.deleted", map[string]any{"user": map[string]any{"userId": "bob"}}); status != http.StatusNoContent {
		t.Fatalf("user.deleted: %d", status)
	}
	var after chatv1.Conversation
	e.api("alice", http.MethodGet, fmt.Sprintf("/v1/conversations/%d", g.GetConversationId()), nil, &after)
	if after.GetMemberCount() != 2 {
		t.Fatalf("after deleting bob %v", &after)
	}

	// The webhook is on the internal listener alone.
	if status := post(t, "http://"+e.addrs["http"].String()+"/hooks/ward", "{}"); status == http.StatusNoContent || status == http.StatusUnauthorized {
		t.Fatalf("webhook served on the API: %d", status)
	}

	// Unsigned: refused.
	if status := post(t, "http://"+e.addrs["internal"].String()+"/hooks/ward", `{"type":"user.deleted","data":{"appId":"app-1","user":{"userId":"alice"}}}`); status != http.StatusUnauthorized {
		t.Fatalf("unsigned webhook: %d", status)
	}
	if status := e.webhook("something.else", map[string]any{}); status != http.StatusNoContent {
		t.Fatalf("other webhook: %d", status)
	}
}

func TestDeletedUsersAnonymized(t *testing.T) {
	e := start(t, settings{onDelete: "anonymize"})
	var first chatv1.SendMessageResponse
	e.must("bob", "b1", chatv1.Command_COMMAND_SEND_MESSAGE, &chatv1.SendMessageRequest{
		PeerId: "alice", ClientMsgId: "m1", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "bye",
	}, &first)
	if status := e.webhook("user.deleted", map[string]any{"user": map[string]any{"userId": "bob"}}); status != http.StatusNoContent {
		t.Fatalf("user.deleted: %d", status)
	}
	var page chatv1.PullMessagesResponse
	e.must("alice", "a1", chatv1.Command_COMMAND_PULL_MESSAGES, &chatv1.PullMessagesRequest{ConversationId: first.GetMessage().GetConversationId(), FromSeq: 1}, &page)
	if len(page.GetMessages()) != 1 || page.GetMessages()[0].GetSenderId() != "" || page.GetMessages()[0].GetText() != "bye" {
		t.Fatalf("anonymized history %v", &page)
	}
}

func TestWardEvents(t *testing.T) {
	e := start(t, settings{})
	e.ward.setTargets("bob", target("b1", "fcm", "old", ""))
	g := e.group("alice", "bob", "carol")
	e.send("alice", "a1", g.GetConversationId(), "m1", "one")
	if s := e.push.next(t); s.Token != "old" {
		t.Fatalf("first push to %s", s.Token)
	}

	// Another replica has a warm cache but no JetStream consumer.
	client, err := targets.Dial(wardsdk.ClientConfig{Address: e.ward.grpc.Addr, Insecure: true, SecretKeys: map[string]string{appID: secretKey}}, rpc.ClientOptions{}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	bus, err := memonats.NewBroadcaster(e.nc, memonats.BroadcasterConfig{Name: "ward.events.lark.push_targets"})
	if err != nil {
		t.Fatal(err)
	}
	peer, err := targets.SharedTargets(client, 10, time.Hour, bus)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	token := func() string {
		got, err := peer.Get(t.Context(), appID, "bob")
		if err != nil || len(got) != 1 {
			t.Fatal(got, err)
		}
		return got[0].Token
	}
	if token() != "old" {
		t.Fatal("cold replica")
	}
	// A session that ends over NATS drops the cached tokens.
	e.ward.setTargets("bob", target("b2", "fcm", "new", ""))
	e.event("session.ended", map[string]any{"userId": "bob", "sessionId": "b1", "reason": "logout"})
	eventually(t, "peer sees replacement", func() bool { return token() == "new" })
	eventually(t, "tokens read again", func() bool { return pushesTo(e, g, "new") })

	// A user's new name, then their deletion.
	e.event("user.updated", map[string]any{"user": map[string]any{"userId": "alice", "username": "ali"}})
	e.ward.setTargets("bob", target("b2", "fcm", "newer", ""))
	e.event("session.push_tokens_changed", map[string]any{"userId": "bob", "sessionId": "b2", "providers": []string{"fcm"}})
	eventually(t, "peer sees registered token", func() bool { return token() == "newer" })
	eventually(t, "name and tokens", func() bool {
		e.send("alice", "a1", g.GetConversationId(), "n"+strconv.FormatInt(time.Now().UnixNano(), 10), "hi")
		s := e.push.next(t)
		return s.Token == "newer" && s.Notification.Body == "ali: hi"
	})
	e.event("user.deleted", map[string]any{"user": map[string]any{"userId": "bob"}})
	eventually(t, "bob removed", func() bool {
		var after chatv1.Conversation
		e.api("alice", http.MethodGet, fmt.Sprintf("/v1/conversations/%d", g.GetConversationId()), nil, &after)
		return after.GetMemberCount() == 2
	})
}

// pushesTo sends a message to the group and reports whether its push went
// to token.
func pushesTo(e *env, g *chatv1.Conversation, token string) bool {
	e.send("alice", "a1", g.GetConversationId(), "p"+strconv.FormatInt(time.Now().UnixNano(), 10), "ping")
	return e.push.next(e.t).Token == token
}

// post posts a JSON body to url and returns the status.
func post(t *testing.T, url, body string) int {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode
}
