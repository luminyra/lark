package lark_test

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/luminyra/disc"
	"github.com/luminyra/dove"
	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/lark/event"
	lark "github.com/luminyra/lark/sdk/go"
	"github.com/luminyra/seal/pass"
	"github.com/luminyra/trans/rpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

// chat is a fake ChatService that records who called it, as lark reads
// the caller: the signed identity, or the Bearer token.
type chat struct {
	chatv1.UnimplementedChatServiceServer
	verifier *pass.Verifier
	admin    *admin

	mu      sync.Mutex
	callers []string
	sent    []*chatv1.SendMessageRequest
	pulls   []*chatv1.PullMessagesRequest
}

type mdCarrier metadata.MD

func (m mdCarrier) Get(name string) string { return strings.Join(metadata.MD(m).Get(name), "\n") }
func (m mdCarrier) Set(name, value string) { metadata.MD(m).Set(name, value) }
func (m mdCarrier) Del(name string)        { metadata.MD(m).Delete(name) }
func (m mdCarrier) Keys() []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

func (c *chat) record(ctx context.Context) error {
	md, _ := metadata.FromIncomingContext(ctx)
	caller := ""
	if len(md.Get(pass.HeaderSignature)) > 0 {
		id, err := c.verifier.Read(mdCarrier(md))
		if err != nil {
			return err
		}
		caller = "identity:" + id.Issuer + "|" + id.App + "|" + id.Subject + "|" + id.Device + "|" + id.AuthMethod
	} else if auth := md.Get("authorization"); len(auth) > 0 {
		caller = strings.Join(auth, ",")
	}
	c.mu.Lock()
	c.callers = append(c.callers, caller)
	c.mu.Unlock()
	return nil
}

func (c *chat) SendMessage(ctx context.Context, req *chatv1.SendMessageRequest) (*chatv1.SendMessageResponse, error) {
	if err := c.record(ctx); err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.sent = append(c.sent, req)
	c.mu.Unlock()
	return &chatv1.SendMessageResponse{Message: &chatv1.Message{ConversationId: req.GetConversationId(), Seq: 7, Text: req.GetText()}, Duplicate: req.GetClientMsgId() == "again"}, nil
}

// PullMessages serves the seqs 1 to 5, two at a time.
func (c *chat) PullMessages(ctx context.Context, req *chatv1.PullMessagesRequest) (*chatv1.PullMessagesResponse, error) {
	c.mu.Lock()
	c.pulls = append(c.pulls, req)
	c.mu.Unlock()
	if req.GetConversationId() == 404 {
		return nil, errors.New("no such conversation")
	}
	var out []*chatv1.Message
	seq, step := req.GetFromSeq(), int64(1)
	if req.GetDirection() == chatv1.Direction_DIRECTION_BACKWARD {
		step = -1
		if seq == 0 {
			seq = 5
		}
	}
	for ; seq >= 1 && seq <= 5 && len(out) < 2; seq += step {
		out = append(out, &chatv1.Message{Seq: seq})
	}
	return &chatv1.PullMessagesResponse{Messages: out, MaxSeq: 5, HasMore: seq >= 1 && seq <= 5}, nil
}

func (c *chat) ListConversations(_ context.Context, req *chatv1.ListConversationsRequest) (*chatv1.ListConversationsResponse, error) {
	if req.GetAttributeKey() != "" {
		return &chatv1.ListConversationsResponse{Conversations: []*chatv1.Conversation{{ConversationId: 9, Attributes: map[string]string{req.GetAttributeKey(): req.GetAttributeValue()}}}}, nil
	}
	if req.GetPageToken() == "" {
		return &chatv1.ListConversationsResponse{Conversations: []*chatv1.Conversation{{ConversationId: 1}, {ConversationId: 2}}, NextPageToken: "p2"}, nil
	}
	return &chatv1.ListConversationsResponse{Conversations: []*chatv1.Conversation{{ConversationId: 3}}}, nil
}

func (c *chat) CreateGroup(_ context.Context, req *chatv1.CreateGroupRequest) (*chatv1.Conversation, error) {
	if req.GetName() == "" {
		return nil, errors.New("no name")
	}
	return &chatv1.Conversation{ConversationId: 5, Name: req.GetName() + "/" + req.GetClientGroupId() + "/" + req.GetAvatarKey() + "/" + strings.Join(req.GetMemberIds(), ",")}, nil
}

func (c *chat) GetRules(context.Context, *chatv1.GetRulesRequest) (*chatv1.Rules, error) {
	return &chatv1.Rules{EditWindowSeconds: 60}, nil
}

func (c *chat) GetNotificationSettings(context.Context, *chatv1.GetNotificationSettingsRequest) (*chatv1.NotificationSettings, error) {
	return &chatv1.NotificationSettings{Language: "en"}, nil
}

func (c *chat) UpdateNotificationSettings(_ context.Context, req *chatv1.UpdateNotificationSettingsRequest) (*chatv1.NotificationSettings, error) {
	return req.GetSettings(), nil
}

func (c *chat) MarkUnread(_ context.Context, req *chatv1.MarkUnreadRequest) (*chatv1.MarkUnreadResponse, error) {
	if req.GetConversationId() == 404 {
		return nil, errors.New("no such conversation")
	}
	return &chatv1.MarkUnreadResponse{}, nil
}

func (c *chat) ReportMessages(_ context.Context, req *chatv1.ReportMessagesRequest) (*chatv1.ReportMessagesResponse, error) {
	if req.GetConversationId() == 404 {
		return nil, errors.New("no such conversation")
	}
	return &chatv1.ReportMessagesResponse{ReportId: req.GetSeqs()[len(req.GetSeqs())-1], Duplicate: req.GetKind() == "spam" && req.GetNote() == "again"}, nil
}

func (c *chat) AddReaction(_ context.Context, req *chatv1.AddReactionRequest) (*chatv1.AddReactionResponse, error) {
	if req.GetSeq() == 404 {
		return nil, errors.New("no such message")
	}
	return &chatv1.AddReactionResponse{Reactions: []*chatv1.ReactionCount{{Emoji: req.GetEmoji(), Count: 1, Mine: true}}}, nil
}

func (c *chat) RemoveReaction(_ context.Context, req *chatv1.RemoveReactionRequest) (*chatv1.RemoveReactionResponse, error) {
	if req.GetSeq() == 404 {
		return nil, errors.New("no such message")
	}
	return &chatv1.RemoveReactionResponse{}, nil
}

func (c *chat) ListReactions(_ context.Context, req *chatv1.ListReactionsRequest) (*chatv1.ListReactionsResponse, error) {
	if req.GetPageToken() == "" {
		return &chatv1.ListReactionsResponse{Reactions: []*chatv1.Reaction{{UserId: "ada", Emoji: req.GetEmoji()}}, NextPageToken: "p2"}, nil
	}
	return &chatv1.ListReactionsResponse{Reactions: []*chatv1.Reaction{{UserId: "bob", Emoji: req.GetEmoji()}}}, nil
}

// SearchMessages serves the hits 3 to 1, two at a time.
func (c *chat) SearchMessages(_ context.Context, req *chatv1.SearchMessagesRequest) (*chatv1.SearchMessagesResponse, error) {
	if req.GetQuery() != "tea" {
		return nil, errors.New("no such query")
	}
	hit := func(seq int64) *chatv1.SearchHit { return &chatv1.SearchHit{Message: &chatv1.Message{Seq: seq}} }
	if req.GetPageToken() == "" {
		return &chatv1.SearchMessagesResponse{Hits: []*chatv1.SearchHit{hit(3), hit(2)}, NextPageToken: "p2"}, nil
	}
	return &chatv1.SearchMessagesResponse{Hits: []*chatv1.SearchHit{hit(1)}}, nil
}

func (c *chat) ListMembers(_ context.Context, req *chatv1.ListMembersRequest) (*chatv1.ListMembersResponse, error) {
	if req.GetConversationId() == 404 {
		return nil, errors.New("no such conversation")
	}
	return &chatv1.ListMembersResponse{Members: []*chatv1.Member{{UserId: "ada"}, {UserId: "bob"}}}, nil
}

// admin is a fake AdminService that records the authorization of each
// call and whether it carried a signed identity.
type admin struct {
	chatv1.UnimplementedAdminServiceServer
	mu    sync.Mutex
	calls []string
}

func (a *admin) CreateGroup(_ context.Context, req *chatv1.AdminServiceCreateGroupRequest) (*chatv1.AdminServiceCreateGroupResponse, error) {
	if req.GetOwnerId() == "" {
		return nil, errors.New("no owner")
	}
	return &chatv1.AdminServiceCreateGroupResponse{
		Conversation: &chatv1.Conversation{ConversationId: 6, OwnerId: req.GetOwnerId(), Name: req.GetName(), Attributes: req.GetAttributes()},
		Duplicate:    req.GetClientGroupId() == "again",
	}, nil
}

func (a *admin) SetConversationAttributes(_ context.Context, req *chatv1.SetConversationAttributesRequest) (*chatv1.SetConversationAttributesResponse, error) {
	if req.GetConversationId() == 404 {
		return nil, errors.New("no such conversation")
	}
	attrs := map[string]string{"kept": "1"}
	maps.Copy(attrs, req.GetSet())
	for _, k := range req.GetRemove() {
		delete(attrs, k)
	}
	return &chatv1.SetConversationAttributesResponse{Attributes: attrs, Seq: 4}, nil
}

func (a *admin) SetDirectAccess(ctx context.Context, req *chatv1.SetDirectAccessRequest) (*chatv1.SetDirectAccessResponse, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	a.mu.Lock()
	a.calls = append(a.calls, strings.Join(md.Get("authorization"), ",")+"|"+strings.Join(md.Get(pass.HeaderSubject), ","))
	a.mu.Unlock()
	allowed := req.GetDecision() == chatv1.DirectAccessDecision_DIRECT_ACCESS_DECISION_ALLOW
	return &chatv1.SetDirectAccessResponse{
		Access:  &chatv1.DirectAccess{Allowed: allowed, Decision: req.GetDecision(), Revision: req.GetRevision()},
		Applied: req.GetRevision() > 1,
	}, nil
}

func secret(t *testing.T) ([]byte, string) {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b, base64.StdEncoding.EncodeToString(b)
}

func serve(t *testing.T, key []byte) (*chat, string) {
	t.Helper()
	v, err := pass.NewVerifier(pass.VerifierConfig{Secrets: [][]byte{key}})
	if err != nil {
		t.Fatal(err)
	}
	fake := &chat{verifier: v, admin: &admin{}}
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := grpc.NewServer()
	chatv1.RegisterChatServiceServer(s, fake)
	chatv1.RegisterAdminServiceServer(s, fake.admin)
	go func() { _ = s.Serve(lis) }()
	t.Cleanup(s.Stop)
	return fake, lis.Addr().String()
}

func dial(t *testing.T, cfg lark.ClientConfig) *lark.Client {
	t.Helper()
	cfg.Insecure = true
	c, err := lark.Dial(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestDialValidates(t *testing.T) {
	if _, err := lark.Dial(lark.ClientConfig{}); err == nil {
		t.Error("no address: want an error")
	}
	if _, err := lark.Dial(lark.ClientConfig{Address: "x:1", IdentitySecret: "%%%"}); err == nil {
		t.Error("secret not base64: want an error")
	}
	if _, err := lark.Dial(lark.ClientConfig{Address: "x:1", IdentitySecret: "c2hvcnQ"}); err == nil {
		t.Error("short secret: want an error")
	}
	c, err := lark.Dial(lark.ClientConfig{Address: "localhost:1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := lark.Dial(lark.ClientConfig{Address: "localhost:1"}, grpc.WithContextDialer(nil), grpc.WithTransportCredentials(nil)); err == nil {
		t.Error("nil transport credentials: want an error")
	}
}

func TestSendAsUserAndAs(t *testing.T) {
	key, encoded := secret(t)
	fake, addr := serve(t, key)
	c := dial(t, lark.ClientConfig{Address: addr, IdentitySecret: encoded, Issuer: "https://ward.example"})
	ctx := context.Background()

	msg, dup, err := c.SendText(lark.AsUser(ctx, "tok"), lark.Text{ConversationID: 9, ClientMsgID: "m-1", Text: "hi", Mentions: []string{"bob"}, ReplyToSeq: 3})
	if err != nil || dup || msg.GetSeq() != 7 || msg.GetText() != "hi" {
		t.Fatalf("SendText as user = %v, %v, %v", msg, dup, err)
	}
	_, dup, err = c.SendText(lark.As(ctx, lark.Caller{App: "app-1", User: "agent:helper", Device: "d1"}), lark.Text{PeerID: "ada", ClientMsgID: "again", Text: "yo"})
	if err != nil || !dup {
		t.Fatalf("SendText as agent: dup %v, err %v", dup, err)
	}
	// A later AsUser takes the place of an earlier one.
	if _, _, err := c.SendText(lark.AsUser(lark.AsUser(ctx, "tok"), "other"), lark.Text{ConversationID: 9, ClientMsgID: "m-2", Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	want := []string{"Bearer tok", "identity:https://ward.example|app-1|agent:helper|d1|service", "Bearer other"}
	if !slices.Equal(fake.callers, want) {
		t.Errorf("callers = %q, want %q", fake.callers, want)
	}
	first := fake.sent[0]
	if first.GetKind() != chatv1.MessageKind_MESSAGE_KIND_TEXT || first.GetReplyToSeq() != 3 || !slices.Equal(first.GetMentions(), []string{"bob"}) {
		t.Errorf("request = %v", first)
	}
	if fake.sent[1].GetPeerId() != "ada" {
		t.Errorf("peer = %q", fake.sent[1].GetPeerId())
	}
}

func TestAsErrors(t *testing.T) {
	_, addr := serve(t, make([]byte, 32))
	c := dial(t, lark.ClientConfig{Address: addr})
	ctx := lark.As(context.Background(), lark.Caller{App: "a", User: "u"})
	if _, _, err := c.SendText(ctx, lark.Text{ConversationID: 1, ClientMsgID: "x"}); !errors.Is(err, lark.ErrNoIdentitySecret) {
		t.Errorf("without a secret: %v", err)
	}
	_, encoded := secret(t)
	c = dial(t, lark.ClientConfig{Address: addr, IdentitySecret: encoded})
	if _, _, err := c.SendText(lark.As(context.Background(), lark.Caller{App: "a"}), lark.Text{}); err == nil {
		t.Error("caller without user: want an error")
	}
	if _, _, err := c.SendText(lark.As(context.Background(), lark.Caller{App: "a", User: "bad user\n"}), lark.Text{}); err == nil {
		t.Error("invalid identity value: want an error")
	}
}

func seqs(t *testing.T, c *lark.Client, from int64, backward bool) []int64 {
	t.Helper()
	var out []int64
	for m, err := range c.History(context.Background(), 1, from, backward, 2) {
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, m.GetSeq())
	}
	return out
}

func TestHistory(t *testing.T) {
	_, addr := serve(t, make([]byte, 32))
	c := dial(t, lark.ClientConfig{Address: addr})
	if got := seqs(t, c, 1, false); !slices.Equal(got, []int64{1, 2, 3, 4, 5}) {
		t.Errorf("forward = %v", got)
	}
	if got := seqs(t, c, 0, true); !slices.Equal(got, []int64{5, 4, 3, 2, 1}) {
		t.Errorf("backward = %v", got)
	}
	for m, err := range c.History(context.Background(), 1, 1, false, 2) {
		if err != nil || m.GetSeq() != 1 {
			t.Fatalf("first = %v, %v", m, err)
		}
		break
	}
	var failed error
	for _, err := range c.History(context.Background(), 404, 1, false, 0) {
		failed = err
	}
	if failed == nil {
		t.Error("want the error of PullMessages")
	}
}

func TestPages(t *testing.T) {
	_, addr := serve(t, make([]byte, 32))
	c := dial(t, lark.ClientConfig{Address: addr})
	var ids []int64
	for conv, err := range c.Conversations(context.Background(), 0) {
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, conv.GetConversationId())
	}
	if !slices.Equal(ids, []int64{1, 2, 3}) {
		t.Errorf("conversations = %v", ids)
	}
	for range c.Conversations(context.Background(), 0) {
		break
	}
	search := &chatv1.SearchMessagesRequest{Query: "tea"}
	var hits []int64
	for h, err := range c.Search(context.Background(), search) {
		if err != nil {
			t.Fatal(err)
		}
		hits = append(hits, h.GetMessage().GetSeq())
	}
	if !slices.Equal(hits, []int64{3, 2, 1}) || search.GetPageToken() != "" {
		t.Errorf("hits = %v, request %v", hits, search)
	}
	for h, err := range c.Search(context.Background(), &chatv1.SearchMessagesRequest{Query: "tea", PageToken: "p2"}) {
		if err != nil || h.GetMessage().GetSeq() != 1 {
			t.Errorf("from a page: %v, %v", h, err)
		}
	}
	var refused error
	for _, err := range c.Search(context.Background(), &chatv1.SearchMessagesRequest{}) {
		refused = err
	}
	if refused == nil {
		t.Error("want the error of SearchMessages")
	}
	var users []string
	for m, err := range c.Members(context.Background(), 1, 0) {
		if err != nil {
			t.Fatal(err)
		}
		users = append(users, m.GetUserId())
	}
	if !slices.Equal(users, []string{"ada", "bob"}) {
		t.Errorf("members = %v", users)
	}
	for _, err := range c.Members(context.Background(), 404, 0) {
		if err == nil {
			t.Error("want the error of ListMembers")
		}
	}
}

func TestReactions(t *testing.T) {
	_, addr := serve(t, make([]byte, 32))
	c := dial(t, lark.ClientConfig{Address: addr})
	ctx := context.Background()
	if on, err := c.React(ctx, 1, 2, "👍"); err != nil || len(on) != 1 || on[0].GetEmoji() != "👍" || !on[0].GetMine() {
		t.Errorf("React = %v, %v", on, err)
	}
	if on, err := c.Unreact(ctx, 1, 2, "👍"); err != nil || len(on) != 0 {
		t.Errorf("Unreact = %v, %v", on, err)
	}
	if _, err := c.React(ctx, 1, 404, "👍"); err == nil {
		t.Error("want the error of AddReaction")
	}
	if _, err := c.Unreact(ctx, 1, 404, "👍"); err == nil {
		t.Error("want the error of RemoveReaction")
	}
	var users []string
	for r, err := range c.Reactions(ctx, 1, 2, "👍", 1) {
		if err != nil || r.GetEmoji() != "👍" {
			t.Fatal(r, err)
		}
		users = append(users, r.GetUserId())
	}
	if !slices.Equal(users, []string{"ada", "bob"}) {
		t.Errorf("Reactions = %v", users)
	}
}

func TestGroups(t *testing.T) {
	_, addr := serve(t, make([]byte, 32))
	c := dial(t, lark.ClientConfig{Address: addr, AdminKey: "lark_id_secret"})
	ctx := context.Background()
	g := lark.Group{Name: "Team", AvatarKey: "k", MemberIDs: []string{"bob", "eve"}, ClientGroupID: "g-1"}
	if got, err := c.CreateGroup(ctx, g); err != nil || got.GetConversationId() != 5 || got.GetName() != "Team/g-1/k/bob,eve" {
		t.Errorf("CreateGroup = %v, %v", got, err)
	}
	if _, err := c.CreateGroup(ctx, lark.Group{}); err == nil {
		t.Error("want the error of CreateGroup")
	}
	attributes := map[string]string{"topic": "billing"}
	for id, again := range map[string]bool{"first": false, "again": true} {
		g.ClientGroupID = id
		got, duplicate, err := c.CreateGroupFor(ctx, "ada", g, attributes)
		if err != nil || duplicate != again || got.GetOwnerId() != "ada" || !maps.Equal(got.GetAttributes(), attributes) {
			t.Errorf("CreateGroupFor %s = %v, %v, %v", id, got, duplicate, err)
		}
	}
	if _, _, err := c.CreateGroupFor(ctx, "", g, nil); err == nil {
		t.Error("want the error of AdminService.CreateGroup")
	}
	if rules, err := c.Rules(ctx); err != nil || rules.GetEditWindowSeconds() != 60 {
		t.Errorf("rules: %v %v", rules, err)
	}
	if s, err := c.NotificationSettings(ctx); err != nil || s.GetLanguage() != "en" {
		t.Errorf("notification settings: %v %v", s, err)
	}
	if s, err := c.UpdateNotificationSettings(ctx, &chatv1.NotificationSettings{Silent: true}); err != nil || !s.GetSilent() {
		t.Errorf("updated notification settings: %v %v", s, err)
	}
	if err := c.MarkUnread(ctx, 1); err != nil {
		t.Error(err)
	}
	if err := c.MarkUnread(ctx, 404); err == nil {
		t.Error("want the error of MarkUnread")
	}
	if id, dup, err := c.ReportMessages(ctx, 1, "spam", "again", 3, 7); err != nil || id != 7 || !dup {
		t.Errorf("report: %d %v %v", id, dup, err)
	}
	if _, _, err := c.ReportMessages(ctx, 404, "spam", "", 3); err == nil {
		t.Error("want the error of ReportMessages")
	}
}

func TestEvents(t *testing.T) {
	var got []string
	e := lark.Events{Message: func(_ context.Context, m event.Message[event.MessageData]) error {
		got = append(got, m.ID+":"+strconv.FormatInt(m.Data.Seq, 10))
		return nil
	}}
	h := lark.Dove(e)
	body := `{"type":"message.created","timestamp":"2026-12-15T09:30:00Z","data":{"appId":"a","conversationId":"1","conversationType":"group","seq":"12","messageId":"5","senderId":"ada","kind":"text"}}`
	if err := h(context.Background(), dove.Message{ID: "e1", Payload: []byte(body)}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []string{"e1:12"}) {
		t.Errorf("handled %v", got)
	}
	err := h(context.Background(), dove.Message{ID: "e2", Payload: []byte("not json")})
	if !errors.Is(err, event.ErrMalformed) {
		t.Errorf("malformed body: %v", err)
	}
	if s := lark.Subjects("", "a"); s != "lark.events.a.>" {
		t.Errorf("Subjects = %q", s)
	}
	broker := dove.NewMemory()
	src, err := broker.Subscribe(lark.Subjects("", "a"), "test")
	if err != nil {
		t.Fatal(err)
	}
	if lark.NewConsumer(src, e, dove.ConsumerConfig{}) == nil {
		t.Error("NewConsumer returned nil")
	}
}

// Connect reaches lark through a disc:/// target.
func TestConnect(t *testing.T) {
	key, encoded := secret(t)
	fake, addr := serve(t, key)
	c, err := lark.Connect(lark.ClientConfig{Address: "disc:///lark", Insecure: true, IdentitySecret: encoded}, rpc.ClientOptions{
		Discoverer: disc.NewStatic(disc.Instance{Service: "lark", Addr: addr}),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if _, _, err := c.SendText(lark.AsUser(t.Context(), "tok"), lark.Text{ConversationID: 9, ClientMsgID: "m-1", Text: "hi"}); err != nil || len(fake.callers) != 1 {
		t.Fatal(err, fake.callers)
	}
	if _, err := lark.Connect(lark.ClientConfig{Address: "disc:///lark"}, rpc.ClientOptions{}); err == nil {
		t.Error("a disc:/// target without a discoverer")
	}
}

func TestAdmin(t *testing.T) {
	key, encoded := secret(t)
	fake, addr := serve(t, key)
	c := dial(t, lark.ClientConfig{Address: addr, IdentitySecret: encoded, AdminKey: " lark_id_secret "})
	// Neither a user's token nor an identity from As reaches AdminService.
	ctx := lark.As(lark.AsUser(context.Background(), "tok"), lark.Caller{App: "a", User: "u"})
	access, applied, err := c.SetDirectAccess(ctx, "ada", "bob", true, 2)
	if err != nil || !applied || !access.GetAllowed() || access.GetRevision() != 2 {
		t.Fatalf("allow: %v %v %v", access, applied, err)
	}
	access, applied, err = c.SetDirectAccess(context.Background(), "ada", "bob", false, 1)
	if err != nil || applied || access.GetDecision() != chatv1.DirectAccessDecision_DIRECT_ACCESS_DECISION_DENY {
		t.Fatalf("deny: %v %v %v", access, applied, err)
	}
	if want := []string{"Bearer lark_id_secret|", "Bearer lark_id_secret|"}; !slices.Equal(fake.admin.calls, want) {
		t.Errorf("calls %q, want %q", fake.admin.calls, want)
	}
	if _, err := c.Admin.GetDirectAccess(context.Background(), &chatv1.GetDirectAccessRequest{}); err == nil {
		t.Error("an unimplemented method answered")
	}

	none := dial(t, lark.ClientConfig{Address: addr})
	if _, _, err := none.SetDirectAccess(context.Background(), "ada", "bob", true, 1); !errors.Is(err, lark.ErrNoAdminKey) {
		t.Errorf("without a key: %v", err)
	}
}
