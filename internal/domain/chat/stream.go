package chat

import (
	"strings"
	"time"
	"unicode/utf8"
)

// StreamState says where a stream stands.
type StreamState int8

const (
	// StreamActive is a stream its sender still appends to.
	StreamActive StreamState = 1
	// StreamFinished is a stream whose text its sender posted as a message.
	StreamFinished StreamState = 2
	// StreamAborted is a stream its sender gave up.
	StreamAborted StreamState = 3
	// StreamExpired is a stream its sender left idle until it timed out.
	StreamExpired StreamState = 4
	// StreamRejected is a stream whose text the word filter refused.
	StreamRejected StreamState = 5
)

// The errors of streams.
var (
	ErrStreamNotFound   = sentinel("LARK_STREAM_NOT_FOUND", "No such stream.")
	ErrStreamEnded      = sentinel("LARK_STREAM_ENDED", "The stream has ended.")
	ErrStreamOutOfOrder = sentinel("LARK_STREAM_OUT_OF_ORDER", "A piece of the stream is missing. Read the stream and append from its next index.")
	ErrTooManyStreams   = sentinel("LARK_TOO_MANY_STREAMS", "You are writing too many streams in this conversation.")
)

// Stream is a text message that its sender writes a piece at a time, such
// as an agent's answer, and that the members' devices watch grow. It takes
// no seq and counts as nothing until its sender finishes it, which posts
// its text as an ordinary Text message.
type Stream struct {
	ID             int64
	ConversationID int64
	App            string
	SenderID       string
	// ClientMsgID names the message that finishing the stream posts, and
	// the stream itself: starting again with it finds the stream.
	ClientMsgID string
	// Text is what the sender appended, before the word filter.
	Text string
	// NextIndex is the index of the next piece: how many pieces Text holds.
	NextIndex int
	State     StreamState
	// Seq is the seq of the message of a finished stream.
	Seq int64
	// ReplyToSeq, Mentions and MentionAll are the final message's.
	ReplyToSeq int64
	Mentions   []string
	MentionAll bool
	CreatedAt  time.Time
	UpdatedAt  time.Time
	// ExpiresAt is when an active stream ends unless its sender appends.
	ExpiresAt time.Time
}

// Live reports whether s is active at now: started, not ended, and not
// idle past ExpiresAt.
func (s Stream) Live(now time.Time) bool { return s.State == StreamActive && now.Before(s.ExpiresAt) }

// Append adds piece, numbered index, to the end of s, within limits. An
// index below NextIndex is a retry of a piece s has, and changes nothing:
// Append reports it as a duplicate. An index above NextIndex would leave a
// piece out and fails with ErrStreamOutOfOrder.
func (s *Stream) Append(index int, piece string, limits Limits) (bool, error) {
	switch {
	case index < 0:
		return false, Invalid("index", "index must not be negative")
	case index < s.NextIndex:
		return true, nil
	case index > s.NextIndex:
		return false, ErrStreamOutOfOrder
	case piece == "":
		return false, Invalid("text", "text is required")
	case !utf8.ValidString(piece):
		return false, Invalid("text", "text must be UTF-8")
	case len(s.Text)+len(piece) > limits.MaxTextBytes:
		return false, TooLarge("text")
	}
	s.Text += piece
	s.NextIndex++
	return false, nil
}

// CheckClientMsgID validates the client's ID of a message: 1 to
// MaxClientMsgID characters without spaces.
func CheckClientMsgID(id string) error { return checkClientID("client_msg_id", id) }

func checkClientID(field, id string) error {
	if id == "" || len(id) > MaxClientMsgID || strings.ContainsFunc(id, isSpaceOrControl) {
		return Invalid(field, field+" must be 1 to 64 characters without spaces")
	}
	return nil
}

// Grown returns how the text that members see went from was to now: the
// piece to add to the end of was, or, when the word filter rewrote what
// was already shown, now as a whole, with replace.
func Grown(was, now string) (piece string, replace bool) {
	if rest, ok := strings.CutPrefix(now, was); ok {
		return rest, false
	}
	return now, true
}
