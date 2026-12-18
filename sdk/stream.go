package lark

import (
	"context"
	"sync"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
)

// StreamStart starts a stream: a text message written a piece at a time,
// such as an agent's answer, which the members' connected devices watch
// grow and which FinishStream posts as an ordinary message.
type StreamStart struct {
	ConversationID int64
	// ClientMsgID names the stream and the message that finishing it
	// posts, such as a UUID. Required: starting again with the same ID
	// returns the same stream, to resume it after a crash or a timeout.
	ClientMsgID string
	// Mentions, MentionAll and ReplyToSeq are the final message's.
	Mentions   []string
	MentionAll bool
	ReplyToSeq int64
}

// Stream is a stream that the backend writes. Its methods take turns, so
// it is safe for concurrent use, though pieces from several goroutines
// land in whichever order they take their turns.
type Stream struct {
	c  *Client
	mu sync.Mutex
	// pb is the stream as lark last returned it.
	pb   *chatv1.Stream
	next int32
}

// StartStream starts a stream in a conversation and reports whether it
// was started before with the same ClientMsgID, in which case the stream
// is that one, with the pieces it has: Append carries on after them. Call
// it with a context from AsUser or As, as the stream's sender, and the
// stream's other methods with the same caller.
func (c *Client) StartStream(ctx context.Context, s StreamStart) (*Stream, bool, error) {
	resp, err := c.Chat.StartStream(ctx, &chatv1.StartStreamRequest{
		ConversationId: s.ConversationID, ClientMsgId: s.ClientMsgID,
		Mentions: s.Mentions, MentionAll: s.MentionAll, ReplyToSeq: s.ReplyToSeq,
	})
	if err != nil {
		return nil, false, err
	}
	st := resp.GetStream()
	return &Stream{c: c, pb: st, next: st.GetNextIndex()}, resp.GetDuplicate(), nil
}

// ID returns the stream's ID, which its deltas and its message name.
func (s *Stream) ID() int64 { return s.pb.GetStreamId() }

// ConversationID returns the stream's conversation.
func (s *Stream) ConversationID() int64 { return s.pb.GetConversationId() }

// NextIndex returns the number of pieces that lark has.
func (s *Stream) NextIndex() int32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.next
}

// Append adds text to the end of the stream. It numbers each piece, so
// calling it again with the same text after an error, such as a timeout
// whose append went through, appends it once. A stream that ended, by
// expiring idle or because the word filter refused its text, fails with
// LARK_STREAM_ENDED.
func (s *Stream) Append(ctx context.Context, text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	resp, err := s.c.Chat.AppendStream(ctx, &chatv1.AppendStreamRequest{
		ConversationId: s.ConversationID(), StreamId: s.ID(), Index: s.next, Text: text,
	})
	if err != nil {
		return err
	}
	s.next = resp.GetNextIndex()
	return nil
}

// Finish posts the stream's text as a message and returns it. Finishing
// again returns the same message.
func (s *Stream) Finish(ctx context.Context) (*chatv1.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	resp, err := s.c.Chat.FinishStream(ctx, &chatv1.FinishStreamRequest{
		ConversationId: s.ConversationID(), StreamId: s.ID(), NextIndex: s.next,
	})
	if err != nil {
		return nil, err
	}
	return resp.GetMessage(), nil
}

// Abort ends the stream without a message, and returns it as it ended.
func (s *Stream) Abort(ctx context.Context) (*chatv1.Stream, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.c.Chat.AbortStream(ctx, &chatv1.AbortStreamRequest{ConversationId: s.ConversationID(), StreamId: s.ID()})
}
