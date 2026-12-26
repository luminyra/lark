package chats

import (
	"cmp"
	"context"
	"slices"

	"github.com/luminyra/lark/internal/domain/chat"
)

// Streams returns the streams of a conversation of the caller that are
// being written, the oldest first, after the one that token names, with their text so far as the word
// filter lets members see it, for a device that comes in mid-stream.
func (s *Service) Streams(ctx context.Context, caller Caller, id int64, token string) ([]chat.Stream, error) {
	if err := checkID(id); err != nil {
		return nil, err
	}
	var after streamPosition
	if token != "" {
		if err := decodeToken(token, &after); err != nil {
			return nil, err
		}
	}
	c, _, err := s.member(ctx, caller, id, false)
	if err != nil {
		return nil, err
	}
	list, err := s.o.Store.LiveStreams(ctx, c.ID, "", s.now())
	if err != nil {
		return nil, err
	}
	// The stream that the token names may have ended since.
	list = slices.DeleteFunc(list, func(x chat.Stream) bool { return x.ID <= after.ID })
	slices.SortFunc(list, func(a, b chat.Stream) int { return cmp.Compare(a.ID, b.ID) })
	for i := range list {
		list[i].Text = s.visible(caller.App, list[i].Text)
	}
	return list, nil
}

// streamPosition is a place in the list of a conversation's streams.
type streamPosition struct {
	ID int64 `json:"s"`
}

// AfterStream returns the token of the page after x.
func AfterStream(x chat.Stream) (string, error) { return encodeToken(streamPosition{x.ID}) }

// GetStream returns a stream of a conversation of the caller, as Streams
// shows it, also once ended, until the housekeeping deletes it.
func (s *Service) GetStream(ctx context.Context, caller Caller, id, stream int64) (chat.Stream, error) {
	if err := checkID(id); err != nil {
		return chat.Stream{}, err
	}
	c, _, err := s.member(ctx, caller, id, false)
	if err != nil {
		return chat.Stream{}, err
	}
	st, err := s.o.Store.Stream(ctx, c.ID, stream)
	if err != nil {
		return chat.Stream{}, err
	}
	if st.State == chat.StreamActive && !st.Live(s.now()) {
		// Idle past its expiry, which the sweep has yet to record.
		st.State = chat.StreamExpired
	}
	st.Text = s.visible(caller.App, st.Text)
	return st, nil
}

// ownStream reads the caller's membership of a conversation and locks
// their stream in it. Another member's stream is not found.
func (s *Service) ownStream(ctx context.Context, caller Caller, id, stream int64) (chat.Conversation, chat.Membership, chat.Stream, error) {
	c, m, err := s.member(ctx, caller, id, false)
	if err != nil {
		return c, m, chat.Stream{}, err
	}
	st, err := s.o.Store.LockStream(ctx, c.ID, stream)
	if err != nil {
		return c, m, chat.Stream{}, err
	}
	if st.SenderID != caller.User {
		return c, m, chat.Stream{}, chat.ErrStreamNotFound
	}
	return c, m, st, nil
}

// ongoing checks that st, locked, is still being written. One idle past
// its expiry is ended as expired here, which the sweep would do later.
// Either way it returns chat.ErrStreamEnded for an ended stream, for the
// caller to return once the transaction commits what it recorded.
func (s *Service) ongoing(ctx context.Context, c chat.Conversation, st *chat.Stream) error {
	if st.State != chat.StreamActive {
		return chat.ErrStreamEnded
	}
	if st.Live(s.now()) {
		return nil
	}
	if err := s.end(ctx, c, "", st, chat.StreamExpired); err != nil {
		return err
	}
	return chat.ErrStreamEnded
}

// end records that st ended in state and tells the members' devices.
func (s *Service) end(ctx context.Context, c chat.Conversation, session string, st *chat.Stream, state chat.StreamState) error {
	st.State, st.UpdatedAt = state, s.now()
	if err := s.o.Store.UpdateStream(ctx, *st); err != nil {
		return err
	}
	return s.tell(ctx, c, session, *st, nil)
}

// tell stages a StreamEvent of st, without its text, which the delta
// carries as much of as the devices need.
func (s *Service) tell(ctx context.Context, c chat.Conversation, session string, st chat.Stream, delta *StreamDelta) error {
	st.Text = ""
	return s.o.Events.Stream(ctx, StreamEvent{App: c.App, Type: c.Type, Session: session, Stream: st, Delta: delta})
}

// check returns text as the word filter of app lets members see it, or fails
// with chat.ErrRejected.
func (s *Service) check(app, text string) (string, error) {
	filter := s.app(app).Filter
	if filter == nil || text == "" {
		return text, nil
	}
	return filter.Check(text)
}

// visible returns text as members of app see it: masked, or empty when the
// filter rejects it.
func (s *Service) visible(app, text string) string {
	shown, err := s.check(app, text)
	if err != nil {
		return ""
	}
	return shown
}
