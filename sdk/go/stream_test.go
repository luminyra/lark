package lark_test

import (
	"context"
	"errors"
	"maps"
	"net"
	"sync"
	"testing"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	lark "github.com/luminyra/lark/sdk/go"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// streams is a fake ChatService that keeps streams as lark does: pieces
// numbered from 0, a retry changing nothing.
type streams struct {
	chatv1.UnimplementedChatServiceServer
	mu       sync.Mutex
	text     map[int64]string
	next     map[int64]int32
	ended    map[int64]bool
	lose     bool // answer the next append with an error after keeping it
	appended int
}

func (f *streams) StartStream(_ context.Context, req *chatv1.StartStreamRequest) (*chatv1.StartStreamResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if req.GetConversationId() == 404 {
		return nil, status.Error(codes.NotFound, "no conversation")
	}
	id := int64(len(req.GetClientMsgId()))
	_, seen := f.next[id]
	if !seen {
		f.next[id] = 0
	}
	return &chatv1.StartStreamResponse{
		Stream:    &chatv1.Stream{StreamId: id, ConversationId: req.GetConversationId(), NextIndex: f.next[id], Text: f.text[id]},
		Duplicate: seen,
	}, nil
}

func (f *streams) AppendStream(_ context.Context, req *chatv1.AppendStreamRequest) (*chatv1.AppendStreamResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := req.GetStreamId()
	switch {
	case f.ended[id]:
		return nil, status.Error(codes.FailedPrecondition, "LARK_STREAM_ENDED")
	case req.GetIndex() > f.next[id]:
		return nil, status.Error(codes.Aborted, "LARK_STREAM_OUT_OF_ORDER")
	case req.GetIndex() == f.next[id]:
		f.text[id] += req.GetText()
		f.next[id]++
		f.appended++
	}
	if f.lose {
		f.lose = false
		return nil, status.Error(codes.Unavailable, "lost")
	}
	return &chatv1.AppendStreamResponse{NextIndex: f.next[id]}, nil
}

func (f *streams) FinishStream(_ context.Context, req *chatv1.FinishStreamRequest) (*chatv1.FinishStreamResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := req.GetStreamId()
	if req.GetNextIndex() != f.next[id] {
		return nil, status.Error(codes.Aborted, "LARK_STREAM_OUT_OF_ORDER")
	}
	f.ended[id] = true
	return &chatv1.FinishStreamResponse{Message: &chatv1.Message{ConversationId: req.GetConversationId(), Seq: 3, Text: f.text[id], StreamId: id}}, nil
}

func (f *streams) AbortStream(_ context.Context, req *chatv1.AbortStreamRequest) (*chatv1.Stream, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ended[req.GetStreamId()] = true
	return &chatv1.Stream{StreamId: req.GetStreamId(), State: chatv1.StreamState_STREAM_STATE_ABORTED}, nil
}

func serveStreams(t *testing.T) (*streams, *lark.Client) {
	t.Helper()
	fake := &streams{text: map[int64]string{}, next: map[int64]int32{}, ended: map[int64]bool{}}
	addr := listen(t, func(s *grpc.Server) { chatv1.RegisterChatServiceServer(s, fake) })
	return fake, dial(t, lark.ClientConfig{Address: addr})
}

func TestStream(t *testing.T) {
	fake, c := serveStreams(t)
	ctx := context.Background()
	st, duplicate, err := c.StartStream(ctx, lark.StreamStart{ConversationID: 7, ClientMsgID: "abc", Mentions: []string{"ada"}})
	if err != nil || duplicate || st.ID() != 3 || st.ConversationID() != 7 {
		t.Fatalf("start: %v %v", duplicate, err)
	}
	if err := st.Append(ctx, "Hel"); err != nil {
		t.Fatal(err)
	}
	// An append whose answer is lost is retried with the same index.
	fake.lose = true
	if err := st.Append(ctx, "lo"); err == nil {
		t.Fatal("a lost answer succeeded")
	}
	if err := st.Append(ctx, "lo"); err != nil {
		t.Fatal(err)
	}
	if fake.text[3] != "Hello" || st.NextIndex() != 2 || fake.appended != 2 {
		t.Fatalf("text %q, next %d", fake.text[3], st.NextIndex())
	}
	// Starting again resumes after the pieces lark has.
	again, duplicate, err := c.StartStream(ctx, lark.StreamStart{ConversationID: 7, ClientMsgID: "abc"})
	if err != nil || !duplicate || again.NextIndex() != 2 {
		t.Fatalf("resume: %v %v", duplicate, err)
	}
	if err := again.Append(ctx, "!"); err != nil {
		t.Fatal(err)
	}
	// The first handle is behind now: lark refuses its finish.
	if _, err := st.Finish(ctx); status.Code(err) != codes.Aborted {
		t.Fatalf("stale finish: %v", err)
	}
	m, err := again.Finish(ctx)
	if err != nil || m.GetText() != "Hello!" || m.GetStreamId() != 3 {
		t.Fatalf("finish: %v %v", m, err)
	}
	if err := again.Append(ctx, "?"); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("append after finish: %v", err)
	}

	other, _, err := c.StartStream(ctx, lark.StreamStart{ConversationID: 7, ClientMsgID: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if ended, err := other.Abort(ctx); err != nil || ended.GetState() != chatv1.StreamState_STREAM_STATE_ABORTED {
		t.Fatalf("abort: %v %v", ended, err)
	}
	if _, _, err := c.StartStream(ctx, lark.StreamStart{ConversationID: 404, ClientMsgID: "x"}); status.Code(err) != codes.NotFound {
		t.Fatalf("start failure: %v", err)
	}
}

func TestAttributes(t *testing.T) {
	key, encoded := secret(t)
	_, addr := serve(t, key)
	c := dial(t, lark.ClientConfig{Address: addr, IdentitySecret: encoded, AdminKey: "lark_id_secret"})
	ctx := context.Background()
	attrs, seq, err := c.SetAttributes(ctx, 1, map[string]string{"agent": "helper"}, "kept")
	if err != nil || seq != 4 || !maps.Equal(attrs, map[string]string{"agent": "helper"}) {
		t.Fatalf("set: %v %d %v", attrs, seq, err)
	}
	if _, _, err := c.SetAttributes(ctx, 404, nil, "x"); err == nil {
		t.Error("want the error of SetConversationAttributes")
	}
	none := dial(t, lark.ClientConfig{Address: addr})
	if _, _, err := none.SetAttributes(ctx, 1, nil, "x"); !errors.Is(err, lark.ErrNoAdminKey) {
		t.Errorf("without a key: %v", err)
	}
	var ids []int64
	for conv, err := range c.ConversationsWith(ctx, "agent", "helper", 0) {
		if err != nil || conv.GetAttributes()["agent"] != "helper" {
			t.Fatalf("filtered: %v %v", conv, err)
		}
		ids = append(ids, conv.GetConversationId())
	}
	if len(ids) != 1 || ids[0] != 9 {
		t.Errorf("conversations %v", ids)
	}
}

// listen serves the services that register registers, until the test ends.
func listen(t *testing.T, register func(*grpc.Server)) string {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := grpc.NewServer()
	register(s)
	go func() { _ = s.Serve(lis) }()
	t.Cleanup(s.Stop)
	return lis.Addr().String()
}
