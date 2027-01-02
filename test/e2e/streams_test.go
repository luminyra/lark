//go:build integration

package e2e

import (
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/lark/event"
	"github.com/luminyra/moor"
	"github.com/luminyra/seal/pass"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// streamFrame waits for the next stream delta, stream notice or message
// push of a finished stream, skipping other frames, and decodes it.
func (c *client) streamFrame() proto.Message {
	c.t.Helper()
	f := c.expect(func(f moor.Frame) bool {
		if f.Kind != moor.KindPush {
			return false
		}
		switch f.Command {
		case uint32(chatv1.Command_COMMAND_STREAM_DELTA), uint32(chatv1.Command_COMMAND_STREAM_NOTICE):
			return true
		case uint32(chatv1.Command_COMMAND_MESSAGE_PUSH):
			var p chatv1.MessagePush
			return proto.Unmarshal(f.Payload, &p) == nil && p.GetMessage().GetStreamId() != 0
		}
		return false
	})
	var out proto.Message
	switch f.Command {
	case uint32(chatv1.Command_COMMAND_STREAM_DELTA):
		out = &chatv1.StreamDelta{}
	case uint32(chatv1.Command_COMMAND_STREAM_NOTICE):
		out = &chatv1.StreamNotice{}
	default:
		out = &chatv1.MessagePush{}
	}
	if err := proto.Unmarshal(f.Payload, out); err != nil {
		c.t.Fatal(err)
	}
	return out
}

// signed is a gRPC context of user, as a backend that holds a gateway
// secret calls with the SDK's As.
func (e *env) signed(user string) metadata.MD {
	e.t.Helper()
	md := metadata.MD{}
	if err := e.gateway.Write(mdCarrier(md), pass.Identity{Subject: user, App: appID, AuthMethod: "service"}); err != nil {
		e.t.Fatal(err)
	}
	return md
}

// TestStreamsOverEveryTransport writes a stream over pier, HTTP and gRPC
// and checks what the members' devices see, in order.
func TestStreamsOverEveryTransport(t *testing.T) {
	t.Parallel()
	e := start(t, settings{extra: "\n[events]\nenabled = true\ninterval = \"100ms\"\n"})
	g := e.group("alice", "bob")
	id := g.GetConversationId()
	b := e.backend("streams")
	bob := e.connect("bob", "b1")
	a2 := e.connect("alice", "a2")

	var started chatv1.StartStreamResponse
	e.must("alice", "a1", chatv1.Command_COMMAND_START_STREAM, &chatv1.StartStreamRequest{ConversationId: id, ClientMsgId: "s1", Mentions: []string{"bob"}}, &started)
	st := started.GetStream()
	if st.GetStreamId() == 0 || st.GetState() != chatv1.StreamState_STREAM_STATE_ACTIVE || st.GetExpireTime() == nil || started.GetDuplicate() {
		t.Fatalf("started %v", &started)
	}
	// Both bob and alice's other device hear it start.
	for _, c := range []*client{bob, a2} {
		if n, ok := c.streamFrame().(*chatv1.StreamNotice); !ok || n.GetStream().GetStreamId() != st.GetStreamId() || n.GetStream().GetState() != chatv1.StreamState_STREAM_STATE_ACTIVE {
			t.Fatalf("%s: start notice %v", c.user, n)
		}
	}
	for i, piece := range []string{"Hello", ", da", "rn it"} {
		var out chatv1.AppendStreamResponse
		e.must("alice", "a1", chatv1.Command_COMMAND_APPEND_STREAM, &chatv1.AppendStreamRequest{ConversationId: id, StreamId: st.GetStreamId(), Index: int32(i), Text: piece}, &out)
		if out.GetNextIndex() != int32(i+1) || out.GetDuplicate() {
			t.Fatalf("append %d: %v", i, &out)
		}
	}
	want := []*chatv1.StreamDelta{
		{Index: 0, Text: "Hello"}, {Index: 1, Text: ", da"}, {Index: 2, Text: "Hello, **** it", Replace: true},
	}
	for _, w := range want {
		d, ok := bob.streamFrame().(*chatv1.StreamDelta)
		if !ok || d.GetIndex() != w.GetIndex() || d.GetText() != w.GetText() || d.GetReplace() != w.GetReplace() ||
			d.GetStreamId() != st.GetStreamId() || d.GetSenderId() != "alice" || d.GetExpireTime() == nil {
			t.Fatalf("delta %v, want %v", d, w)
		}
	}
	// A retry is acknowledged and changes nothing; a gap is refused.
	var retried chatv1.AppendStreamResponse
	e.must("alice", "a1", chatv1.Command_COMMAND_APPEND_STREAM, &chatv1.AppendStreamRequest{ConversationId: id, StreamId: st.GetStreamId(), Index: 1, Text: ", da"}, &retried)
	if !retried.GetDuplicate() || retried.GetNextIndex() != 3 {
		t.Fatalf("retry %v", &retried)
	}
	if err := e.call("alice", "a1", chatv1.Command_COMMAND_APPEND_STREAM, &chatv1.AppendStreamRequest{ConversationId: id, StreamId: st.GetStreamId(), Index: 7, Text: "!"}, nil); code(err) != "LARK_STREAM_OUT_OF_ORDER" {
		t.Fatalf("gap: %v", err)
	}
	if err := e.call("bob", "b1", chatv1.Command_COMMAND_APPEND_STREAM, &chatv1.AppendStreamRequest{ConversationId: id, StreamId: st.GetStreamId(), Index: 3, Text: "!"}, nil); code(err) != "LARK_STREAM_NOT_FOUND" {
		t.Fatalf("another's stream: %v", err)
	}

	// A device that comes in mid-stream reads it over any transport.
	var listed chatv1.ListStreamsResponse
	e.must("bob", "b2", chatv1.Command_COMMAND_LIST_STREAMS, &chatv1.ListStreamsRequest{ConversationId: id}, &listed)
	if len(listed.GetStreams()) != 1 || listed.GetStreams()[0].GetText() != "Hello, **** it" || listed.GetStreams()[0].GetNextIndex() != 3 {
		t.Fatalf("listed %v", &listed)
	}
	path := fmt.Sprintf("/v1/conversations/%d/streams", id)
	var overHTTP chatv1.ListStreamsResponse
	if status, problem := e.api("bob", http.MethodGet, path, nil, &overHTTP); status != http.StatusOK || len(overHTTP.GetStreams()) != 1 {
		t.Fatalf("http list: %d %v %v", status, problem, &overHTTP)
	}
	var one chatv1.Stream
	e.must("bob", "b2", chatv1.Command_COMMAND_GET_STREAM, &chatv1.GetStreamRequest{ConversationId: id, StreamId: st.GetStreamId()}, &one)
	if one.GetText() != "Hello, **** it" || one.GetSenderId() != "alice" || one.GetClientMsgId() != "s1" {
		t.Fatalf("get %v", &one)
	}
	grpcChat := e.chat()
	got, err := grpcChat.GetStream(metadata.NewOutgoingContext(t.Context(), e.signed("bob")), &chatv1.GetStreamRequest{ConversationId: id, StreamId: st.GetStreamId()})
	if err != nil || got.GetText() != "Hello, **** it" {
		t.Fatalf("grpc get: %v %v", got, err)
	}

	// Finishing over HTTP posts the message, then ends the stream.
	var finished chatv1.FinishStreamResponse
	if status, problem := e.api("alice", http.MethodPost, fmt.Sprintf("%s/%d:finish", path, st.GetStreamId()), &chatv1.FinishStreamRequest{NextIndex: 3}, &finished); status != http.StatusOK {
		t.Fatalf("finish: %d %v", status, problem)
	}
	m := finished.GetMessage()
	if m.GetStreamId() != st.GetStreamId() || m.GetText() != "Hello, **** it" || m.GetClientMsgId() != "s1" || !slices.Equal(m.GetMentions(), []string{"bob"}) {
		t.Fatalf("finished %v", &finished)
	}
	if p, ok := bob.streamFrame().(*chatv1.MessagePush); !ok || p.GetMessage().GetSeq() != m.GetSeq() || p.GetMessage().GetStreamId() != st.GetStreamId() {
		t.Fatalf("message push %v", p)
	}
	if n, ok := bob.streamFrame().(*chatv1.StreamNotice); !ok || n.GetStream().GetState() != chatv1.StreamState_STREAM_STATE_FINISHED || n.GetStream().GetSeq() != m.GetSeq() {
		t.Fatalf("finish notice %v", n)
	}
	if status, problem := e.api("alice", http.MethodPost, fmt.Sprintf("%s/%d:finish", path, st.GetStreamId()), &chatv1.FinishStreamRequest{NextIndex: 3}, &finished); status != http.StatusOK || !finished.GetDuplicate() {
		t.Fatalf("finish again: %d %v", status, problem)
	}
	status409, problem := e.api("alice", http.MethodPost, fmt.Sprintf("%s/%d:append", path, st.GetStreamId()), &chatv1.AppendStreamRequest{Index: 3, Text: "!"}, nil)
	if reason(problem) != "LARK_STREAM_ENDED" {
		t.Fatalf("append after finish: %d %v", status409, problem)
	}

	// Over gRPC, as a backend writes for an agent.
	agent := metadata.NewOutgoingContext(t.Context(), e.signed("alice"))
	other, err := grpcChat.StartStream(agent, &chatv1.StartStreamRequest{ConversationId: id, ClientMsgId: "s2"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := grpcChat.AppendStream(agent, &chatv1.AppendStreamRequest{ConversationId: id, StreamId: other.GetStream().GetStreamId(), Index: 0, Text: "never mind"}); err != nil {
		t.Fatal(err)
	}
	aborted, err := grpcChat.AbortStream(agent, &chatv1.AbortStreamRequest{ConversationId: id, StreamId: other.GetStream().GetStreamId()})
	if err != nil || aborted.GetState() != chatv1.StreamState_STREAM_STATE_ABORTED {
		t.Fatalf("abort: %v %v", aborted, err)
	}
	if _, err := grpcChat.FinishStream(agent, &chatv1.FinishStreamRequest{ConversationId: id, StreamId: other.GetStream().GetStreamId(), NextIndex: 1}); status.Code(err) != codes.FailedPrecondition || grpcReason(err) != "LARK_STREAM_ENDED" {
		t.Fatalf("finish after abort: %v", err)
	}
	if _, err := grpcChat.GetStream(agent, &chatv1.GetStreamRequest{ConversationId: id, StreamId: 1}); status.Code(err) != codes.NotFound {
		t.Fatalf("no stream: %v", err)
	}
	if n, ok := bob.streamFrame().(*chatv1.StreamNotice); !ok || n.GetStream().GetState() != chatv1.StreamState_STREAM_STATE_ACTIVE {
		t.Fatalf("grpc start %v", n)
	}
	if d, ok := bob.streamFrame().(*chatv1.StreamDelta); !ok || d.GetText() != "never mind" {
		t.Fatalf("grpc delta %v", d)
	}
	if n, ok := bob.streamFrame().(*chatv1.StreamNotice); !ok || n.GetStream().GetState() != chatv1.StreamState_STREAM_STATE_ABORTED || n.GetStream().GetText() != "" {
		t.Fatalf("abort notice %v", n)
	}

	// Other backends hear the finished message, with its stream, and
	// nothing of the pieces. The conversation's events arrive in order,
	// so once a later message is heard, nothing else of the streams is to
	// come.
	var last chatv1.SendMessageResponse
	e.must("alice", "a1", chatv1.Command_COMMAND_SEND_MESSAGE, &chatv1.SendMessageRequest{
		ConversationId: id, ClientMsgId: "after", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "done",
	}, &last)
	var heardAll []heard
	eventually(t, "the later message heard", func() bool {
		heardAll = b.wait(3)
		return slices.ContainsFunc(heardAll, func(h heard) bool {
			return h.t == event.MessageCreated && h.message.Seq == last.GetMessage().GetSeq()
		})
	})
	var created []*event.MessageData
	for _, h := range heardAll {
		if h.t == event.MessageCreated && h.message.StreamID != 0 {
			created = append(created, h.message)
		}
	}
	if !slices.Equal(types(heardAll, id), []event.Type{event.ConversationCreated, event.MessageCreated, event.MessageCreated}) || len(created) != 1 || created[0].StreamID != st.GetStreamId() || created[0].Seq != m.GetSeq() {
		t.Fatalf("heard %+v", heardAll)
	}
}

// TestStreamsExpire leaves a stream idle and checks that devices hear it
// expire.
func TestStreamsExpire(t *testing.T) {
	t.Parallel()
	e := start(t, settings{extra: "\n[streams]\nidle_timeout = \"300ms\"\nsweep = \"50ms\"\nmax_active = 1\n"})
	g := e.group("alice", "bob")
	id := g.GetConversationId()
	bob := e.connect("bob", "b1")
	var started chatv1.StartStreamResponse
	e.must("alice", "a1", chatv1.Command_COMMAND_START_STREAM, &chatv1.StartStreamRequest{ConversationId: id, ClientMsgId: "s1"}, &started)
	if err := e.call("alice", "a1", chatv1.Command_COMMAND_START_STREAM, &chatv1.StartStreamRequest{ConversationId: id, ClientMsgId: "s2"}, nil); code(err) != "LARK_TOO_MANY_STREAMS" {
		t.Fatalf("a second stream: %v", err)
	}
	if n := bob.streamFrame().(*chatv1.StreamNotice); n.GetStream().GetState() != chatv1.StreamState_STREAM_STATE_ACTIVE {
		t.Fatalf("start %v", n)
	}
	deadline := time.Now().Add(5 * time.Second)
	n := bob.streamFrame().(*chatv1.StreamNotice)
	if n.GetStream().GetState() != chatv1.StreamState_STREAM_STATE_EXPIRED || n.GetStream().GetStreamId() != started.GetStream().GetStreamId() || time.Now().After(deadline) {
		t.Fatalf("expiry %v", n)
	}
	if err := e.call("alice", "a1", chatv1.Command_COMMAND_APPEND_STREAM, &chatv1.AppendStreamRequest{ConversationId: id, StreamId: n.GetStream().GetStreamId(), Index: 0, Text: "late"}, nil); code(err) != "LARK_STREAM_ENDED" {
		t.Fatalf("late append: %v", err)
	}
	// Its place is free again.
	e.must("alice", "a1", chatv1.Command_COMMAND_START_STREAM, &chatv1.StartStreamRequest{ConversationId: id, ClientMsgId: "s2"}, &started)
}
