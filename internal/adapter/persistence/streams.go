package persistence

import (
	"context"
	"errors"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/lark/internal/domain/chat"
)

type streamPO struct {
	ID             int64               `db:"id"`
	ConversationID int64               `db:"conversation_id"`
	App            string              `db:"app_id"`
	SenderID       string              `db:"sender_id"`
	ClientMsgID    string              `db:"client_msg_id"`
	Text           string              `db:"text"`
	NextIndex      int                 `db:"next_index"`
	State          int16               `db:"state"`
	Seq            int64               `db:"seq"`
	ReplyToSeq     int64               `db:"reply_to_seq"`
	Mentions       cask.JSON[[]string] `db:"mentions"`
	MentionAll     bool                `db:"mention_all"`
	CreatedAt      time.Time           `db:"created_at"`
	UpdatedAt      time.Time           `db:"updated_at"`
	ExpiresAt      time.Time           `db:"expires_at"`
}

const streamColumns = "id, conversation_id, app_id, sender_id, client_msg_id, text, next_index, state, seq, reply_to_seq, mentions, mention_all, created_at, updated_at, expires_at"

func (po streamPO) domain() chat.Stream {
	st := chat.Stream{
		ID: po.ID, ConversationID: po.ConversationID, App: po.App, SenderID: po.SenderID, ClientMsgID: po.ClientMsgID,
		Text: po.Text, NextIndex: po.NextIndex, State: chat.Enum[chat.StreamState](po.State), Seq: po.Seq,
		ReplyToSeq: po.ReplyToSeq, MentionAll: po.MentionAll,
		CreatedAt: po.CreatedAt.UTC(), UpdatedAt: po.UpdatedAt.UTC(), ExpiresAt: po.ExpiresAt.UTC(),
	}
	if len(po.Mentions.V) > 0 {
		st.Mentions = po.Mentions.V
	}
	return st
}

func streams(pos []streamPO) []chat.Stream {
	out := make([]chat.Stream, len(pos))
	for i, po := range pos {
		out[i] = po.domain()
	}
	return out
}

func (s *Store) InsertStream(ctx context.Context, st chat.Stream) (bool, error) {
	mentions := st.Mentions
	if mentions == nil {
		mentions = []string{}
	}
	result, err := s.db.Exec(ctx, "INSERT INTO streams ("+streamColumns+`)
		VALUES (@id, @c, @app, @sender, @client, @text, @next, @state, @seq, @reply, @mentions, @all, @created, @updated, @expires)
		ON CONFLICT (conversation_id, sender_id, client_msg_id) DO NOTHING`, cask.Args{
		"id": st.ID, "c": st.ConversationID, "app": st.App, "sender": st.SenderID, "client": st.ClientMsgID,
		"text": st.Text, "next": st.NextIndex, "state": int16(st.State), "seq": st.Seq, "reply": st.ReplyToSeq,
		"mentions": cask.JSON[[]string]{V: mentions}, "all": st.MentionAll,
		"created": st.CreatedAt, "updated": st.UpdatedAt, "expires": st.ExpiresAt,
	})
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func (s *Store) stream(ctx context.Context, where, lock string, args cask.Args) (chat.Stream, error) {
	po, err := s.db.Get[streamPO](ctx, "SELECT "+streamColumns+" FROM streams WHERE "+where+lock, args)
	if errors.Is(err, cask.ErrNotFound) {
		return chat.Stream{}, chat.ErrStreamNotFound
	}
	return po.domain(), err
}

func (s *Store) LockStream(ctx context.Context, conversation, id int64) (chat.Stream, error) {
	return s.stream(ctx, "conversation_id = @c AND id = @id", " FOR UPDATE", cask.Args{"c": conversation, "id": id})
}

func (s *Store) Stream(ctx context.Context, conversation, id int64) (chat.Stream, error) {
	return s.stream(ctx, "conversation_id = @c AND id = @id", "", cask.Args{"c": conversation, "id": id})
}

func (s *Store) StreamByClientID(ctx context.Context, conversation int64, sender, clientID string) (chat.Stream, error) {
	return s.stream(ctx, "conversation_id = @c AND sender_id = @sender AND client_msg_id = @client", "",
		cask.Args{"c": conversation, "sender": sender, "client": clientID})
}

func (s *Store) UpdateStream(ctx context.Context, st chat.Stream) error {
	_, err := s.db.Exec(ctx, `
		UPDATE streams SET text = @text, next_index = @next, state = @state, seq = @seq, updated_at = @updated, expires_at = @expires
		WHERE id = @id`, cask.Args{
		"id": st.ID, "text": st.Text, "next": st.NextIndex, "state": int16(st.State), "seq": st.Seq,
		"updated": st.UpdatedAt, "expires": st.ExpiresAt,
	})
	return err
}

func (s *Store) LiveStreams(ctx context.Context, conversation int64, sender string, now time.Time) ([]chat.Stream, error) {
	pos, err := s.db.List[streamPO](ctx, "SELECT "+streamColumns+` FROM streams
		WHERE conversation_id = @c AND state = @active AND expires_at > @now AND (@sender = '' OR sender_id = @sender)
		ORDER BY created_at, id`, cask.Args{"c": conversation, "active": int16(chat.StreamActive), "now": now, "sender": sender})
	return streams(pos), err
}

func (s *Store) IdleStreams(ctx context.Context, now time.Time, limit int) ([]chat.Stream, error) {
	pos, err := s.db.List[streamPO](ctx, "SELECT "+streamColumns+` FROM streams
		WHERE state = @active AND expires_at <= @now ORDER BY expires_at LIMIT @limit`,
		cask.Args{"active": int16(chat.StreamActive), "now": now, "limit": limit})
	return streams(pos), err
}

func (s *Store) DeleteStreamsBefore(ctx context.Context, t time.Time) (int64, error) {
	result, err := s.db.Exec(ctx, "DELETE FROM streams WHERE state <> @active AND updated_at < @t",
		cask.Args{"active": int16(chat.StreamActive), "t": t})
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
