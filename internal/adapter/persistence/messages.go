package persistence

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/lark/internal/domain/chat"
)

type messagePO struct {
	ConversationID int64                   `db:"conversation_id"`
	Seq            int64                   `db:"seq"`
	ID             int64                   `db:"id"`
	SenderID       string                  `db:"sender_id"`
	Kind           int16                   `db:"kind"`
	ClientMsgID    sql.NullString          `db:"client_msg_id"`
	Content        cask.JSON[chat.Content] `db:"content"`
	TargetSeq      int64                   `db:"target_seq"`
	ReplyToSeq     int64                   `db:"reply_to_seq"`
	StreamID       int64                   `db:"stream_id"`
	MsgCount       int64                   `db:"msg_count"`
	Recalled       bool                    `db:"recalled"`
	EditedAt       sql.NullTime            `db:"edited_at"`
	CreatedAt      time.Time               `db:"created_at"`
}

const messageColumns = "conversation_id, seq, id, sender_id, kind, client_msg_id, content, target_seq, reply_to_seq, stream_id, msg_count, recalled, edited_at, created_at"

func (po messagePO) domain() chat.Message {
	m := chat.Message{
		ID: po.ID, ConversationID: po.ConversationID, Seq: po.Seq, SenderID: po.SenderID, Kind: chat.Enum[chat.Kind](po.Kind),
		ClientMsgID: po.ClientMsgID.String, Content: po.Content.V, TargetSeq: po.TargetSeq, ReplyToSeq: po.ReplyToSeq, StreamID: po.StreamID, MsgCount: po.MsgCount,
		Recalled: po.Recalled, CreatedAt: po.CreatedAt.UTC(),
	}
	if po.EditedAt.Valid {
		m.EditedAt = po.EditedAt.Time.UTC()
	}
	return m
}

// Earlier releases retained edit text after a recall. Mask those legacy
// rows without a deployment-time rewrite. New recalls also erase it at rest.
const visibleMessageColumns = `conversation_id, seq, id, sender_id, kind, client_msg_id,
 CASE WHEN kind = 9 AND EXISTS (
    SELECT FROM messages original WHERE original.conversation_id=messages.conversation_id
    AND original.seq=messages.target_seq AND original.recalled
 ) THEN '{}'::jsonb ELSE content END AS content,
 target_seq, reply_to_seq, stream_id, msg_count, recalled, edited_at, created_at`

func (s *Store) InsertMessage(ctx context.Context, m chat.Message) error {
	_, err := s.db.Exec(ctx, "INSERT INTO messages ("+messageColumns+`, terms)
		VALUES (@c, @seq, @id, @sender, @kind, @client, @content, @target, @reply, @stream, @count, @recalled, @edited, @created, @terms::TEXT::TSVECTOR)`, cask.Args{
		"c": m.ConversationID, "seq": m.Seq, "id": m.ID, "sender": m.SenderID, "kind": int16(m.Kind),
		"client": sql.NullString{String: m.ClientMsgID, Valid: m.ClientMsgID != ""}, "content": cask.JSON[chat.Content]{V: m.Content},
		"target": m.TargetSeq, "reply": m.ReplyToSeq, "stream": m.StreamID, "count": m.MsgCount, "recalled": m.Recalled,
		"edited": sql.NullTime{Time: m.EditedAt, Valid: !m.EditedAt.IsZero()}, "created": m.CreatedAt,
		"terms": s.terms(m),
	})
	return err
}

func (s *Store) message(ctx context.Context, where string, args cask.Args) (chat.Message, error) {
	po, err := s.db.Get[messagePO](ctx, "SELECT "+visibleMessageColumns+" FROM messages WHERE "+where, args)
	if errors.Is(err, cask.ErrNotFound) {
		return chat.Message{}, chat.ErrMessageNotFound
	}
	return po.domain(), err
}

func (s *Store) Message(ctx context.Context, conversation, seq int64) (chat.Message, error) {
	return s.message(ctx, "conversation_id = @c AND seq = @seq", cask.Args{"c": conversation, "seq": seq})
}

// Superseded implements delivery.PushStore. The kinds that count are those that
// members send, chat.Text to chat.Custom.
func (s *Store) Superseded(ctx context.Context, conversation, seq int64) (bool, error) {
	return s.db.Get[bool](ctx, `SELECT EXISTS (SELECT 1 FROM messages WHERE conversation_id = @c AND seq > @seq AND NOT recalled AND kind BETWEEN @first AND @last)`,
		cask.Args{"c": conversation, "seq": seq, "first": int16(chat.Text), "last": int16(chat.Custom)})
}

func (s *Store) MessageByClientID(ctx context.Context, conversation int64, sender, clientID string) (chat.Message, error) {
	return s.message(ctx, "conversation_id = @c AND sender_id = @sender AND client_msg_id = @client",
		cask.Args{"c": conversation, "sender": sender, "client": clientID})
}

func (s *Store) UpdateMessage(ctx context.Context, m chat.Message) error {
	_, err := s.db.Exec(ctx, `
		UPDATE messages SET content = @content, recalled = @recalled, edited_at = @edited, terms = @terms::TEXT::TSVECTOR
		WHERE conversation_id = @c AND seq = @seq`, cask.Args{
		"c": m.ConversationID, "seq": m.Seq, "content": cask.JSON[chat.Content]{V: m.Content}, "recalled": m.Recalled,
		"edited": sql.NullTime{Time: m.EditedAt, Valid: !m.EditedAt.IsZero()},
		"terms":  s.terms(m),
	})
	if err != nil || !m.Recalled {
		return err
	}
	args := cask.Args{"c": m.ConversationID, "seq": m.Seq, "events": []int16{int16(chat.Edit), int16(chat.React)}}
	if _, err := s.db.Exec(ctx, `UPDATE messages SET content = '{}' WHERE conversation_id = @c AND target_seq > 0 AND target_seq = @seq AND kind IN (@events)`, args); err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, "DELETE FROM reactions WHERE conversation_id = @c AND seq = @seq", args)
	return err
}

func (s *Store) AttachmentType(ctx context.Context, conversation, floor int64, key string) (string, error) {
	contentType, err := s.db.Get[string](ctx, `
		SELECT CASE WHEN content->'attachment'->>'key' = @key THEN coalesce(content->'attachment'->>'content_type', '') ELSE '' END AS type FROM messages
		WHERE conversation_id = @c AND seq >= @floor AND NOT recalled AND
			(content->'attachment'->>'key' = @key OR content->'attachment'->>'thumbnail_key' = @key)
		ORDER BY type DESC LIMIT 1`,
		cask.Args{"c": conversation, "floor": floor, "key": key})
	if errors.Is(err, cask.ErrNotFound) {
		return "", chat.ErrNotFound
	}
	return contentType, err
}

func (s *Store) Messages(ctx context.Context, conversation, from, floor int64, limit int, backward bool) ([]chat.Message, error) {
	query := "SELECT " + visibleMessageColumns + " FROM messages WHERE conversation_id = @c AND seq >= @from AND seq >= @floor ORDER BY seq LIMIT @limit"
	if backward {
		query = "SELECT " + visibleMessageColumns + " FROM messages WHERE conversation_id = @c AND seq <= @from AND seq >= @floor ORDER BY seq DESC LIMIT @limit"
	}
	pos, err := s.db.List[messagePO](ctx, query, cask.Args{"c": conversation, "from": from, "floor": floor, "limit": limit})
	out := make([]chat.Message, len(pos))
	for i, po := range pos {
		out[i] = po.domain()
	}
	return out, err
}

func (s *Store) CountAt(ctx context.Context, conversation, seq int64) (int64, error) {
	return s.db.Get[int64](ctx, `
		SELECT coalesce((SELECT msg_count FROM messages WHERE conversation_id = @c AND seq <= @seq ORDER BY seq DESC LIMIT 1), 0)`,
		cask.Args{"c": conversation, "seq": seq})
}

func (s *Store) Anonymize(ctx context.Context, conversation int64, user string) error {
	args := cask.Args{"c": conversation, "u": user}
	if _, err := s.db.Exec(ctx, "UPDATE messages SET sender_id = '', client_msg_id = NULL WHERE conversation_id = @c AND sender_id = @u", args); err != nil {
		return err
	}
	if _, err := s.db.Exec(ctx, "UPDATE reactions SET user_id = '' WHERE conversation_id = @c AND user_id = @u", args); err != nil {
		return err
	}
	// The user's streams hold their words too, and their ID.
	_, err := s.db.Exec(ctx, "DELETE FROM streams WHERE conversation_id = @c AND sender_id = @u", args)
	return err
}

type changePO struct {
	App            string                     `db:"app_id"`
	UserID         string                     `db:"user_id"`
	Seq            int64                      `db:"seq"`
	Type           int16                      `db:"type"`
	ConversationID int64                      `db:"conversation_id"`
	Data           cask.JSON[chat.ChangeData] `db:"data"`
	CreatedAt      time.Time                  `db:"created_at"`
}

// NextChanges moves the head of the user's change log in user_logs, which
// the transaction then holds locked.
func (s *Store) NextChanges(ctx context.Context, app, user string, n int) (int64, error) {
	return s.db.Get[int64](ctx, `
		INSERT INTO user_logs (app_id, user_id, max_seq) VALUES (@app, @u, @n)
		ON CONFLICT (app_id, user_id) DO UPDATE SET max_seq = user_logs.max_seq + excluded.max_seq
		RETURNING max_seq`, cask.Args{"app": app, "u": user, "n": n})
}

func (s *Store) InsertChanges(ctx context.Context, changes []chat.Change) error {
	return insertRows(ctx, s.db, "user_changes (app_id, user_id, seq, type, conversation_id, data, created_at)", changes,
		func(c chat.Change) []any {
			return []any{c.App, c.UserID, c.Seq, int16(c.Type), c.ConversationID, cask.JSON[chat.ChangeData]{V: c.Data}, c.At}
		})
}

func (s *Store) Changes(ctx context.Context, app, user string, after int64, limit int) ([]chat.Change, error) {
	pos, err := s.db.List[changePO](ctx, `
		SELECT app_id, user_id, seq, type, conversation_id, data, created_at FROM user_changes
		WHERE app_id = @app AND user_id = @u AND seq > @after ORDER BY seq LIMIT @limit`,
		cask.Args{"app": app, "u": user, "after": after, "limit": limit})
	out := make([]chat.Change, len(pos))
	for i, po := range pos {
		out[i] = chat.Change{
			App: po.App, UserID: po.UserID, Seq: po.Seq, Type: chat.Enum[chat.ChangeType](po.Type), ConversationID: po.ConversationID,
			At: po.CreatedAt.UTC(), Data: po.Data.V,
		}
	}
	return out, err
}

func (s *Store) LastChange(ctx context.Context, app, user string) (int64, error) {
	return s.db.Get[int64](ctx, "SELECT coalesce((SELECT max_seq FROM user_logs WHERE app_id = @app AND user_id = @u), 0)",
		cask.Args{"app": app, "u": user})
}

func (s *Store) DeleteChangesBefore(ctx context.Context, t time.Time) (int64, error) {
	const batch = 1000
	var total int64
	for {
		result, err := s.db.Exec(ctx, "DELETE FROM user_changes WHERE ctid IN (SELECT ctid FROM user_changes WHERE created_at < @t ORDER BY created_at LIMIT @batch FOR UPDATE SKIP LOCKED)", cask.Args{"t": t, "batch": batch})
		if err != nil {
			return total, err
		}
		n, err := result.RowsAffected()
		total += n
		if err != nil || n < batch {
			return total, err
		}
	}
}

func (s *Store) PutUser(ctx context.Context, app, user, name string, at time.Time) error {
	_, err := s.db.Exec(ctx, `
		INSERT INTO users (app_id, user_id, name, updated_at) VALUES (@app, @u, @name, @at)
		ON CONFLICT (app_id, user_id) DO UPDATE SET name = excluded.name, updated_at = excluded.updated_at
			WHERE users.updated_at < excluded.updated_at OR users.updated_at = excluded.updated_at AND users.name <> ''`,
		cask.Args{"app": app, "u": user, "name": name, "at": at})
	return err
}

func (s *Store) UserName(ctx context.Context, app, user string) (string, error) {
	name, err := s.db.Get[string](ctx, "SELECT name FROM users WHERE app_id = @app AND user_id = @u", cask.Args{"app": app, "u": user})
	if errors.Is(err, cask.ErrNotFound) {
		return "", nil
	}
	return name, err
}

// DeleteUser leaves the row without a name, which reads like none, so that
// PutUser refuses a name from before at, or of the same time.
func (s *Store) DeleteUser(ctx context.Context, app, user string, at time.Time) error {
	return s.db.Tx(ctx, func(ctx context.Context) error {
		if _, err := s.db.Exec(ctx, `
			INSERT INTO users (app_id, user_id, name, updated_at) VALUES (@app, @u, '', @at)
			ON CONFLICT (app_id, user_id) DO UPDATE SET name = '', updated_at = greatest(users.updated_at, excluded.updated_at)`,
			cask.Args{"app": app, "u": user, "at": at}); err != nil {
			return err
		}
		if _, err := s.db.Exec(ctx, "DELETE FROM client_groups WHERE app_id = @app AND creator_id = @u", cask.Args{"app": app, "u": user}); err != nil {
			return err
		}
		if _, err := s.db.Exec(ctx, "DELETE FROM upload_quotas WHERE app_id = @app AND user_id = @u", cask.Args{"app": app, "u": user}); err != nil {
			return err
		}
		if _, err := s.db.Exec(ctx, "DELETE FROM notification_settings WHERE app_id = @app AND user_id = @u", cask.Args{"app": app, "u": user}); err != nil {
			return err
		}
		_, err := s.db.Exec(ctx, "DELETE FROM user_changes WHERE app_id = @app AND user_id = @u", cask.Args{"app": app, "u": user})
		return err
	})
}

// KnownUsers returns the IDs of the users and machines of app that there is
// something of that DeleteUser, ForgetReports or leaving takes away.
func (s *Store) KnownUsers(ctx context.Context, app string) ([]string, error) {
	return s.db.List[string](ctx, `SELECT id FROM (
			SELECT user_id AS id FROM members WHERE app_id = @app
			UNION SELECT user_id FROM users WHERE app_id = @app AND name <> ''
			UNION SELECT user_id FROM user_changes WHERE app_id = @app
			UNION SELECT user_id FROM notification_settings WHERE app_id = @app
			UNION SELECT creator_id FROM client_groups WHERE app_id = @app
			UNION SELECT reporter_id FROM reports WHERE app_id = @app
			UNION SELECT user_id FROM report_users WHERE app_id = @app
		) u WHERE id <> '' ORDER BY id`, cask.Args{"app": app})
}

// Kept is how much there is of a user.
type Kept struct {
	Conversations int `db:"conversations"`
	Reports       int `db:"reports"`
	Changes       int `db:"changes"`
	Name          int `db:"name"`
	Groups        int `db:"groups"`
	Settings      int `db:"settings"`
}

// Kept returns how much there is of a user.
func (s *Store) Kept(ctx context.Context, app, user string) (Kept, error) {
	return s.db.Get[Kept](ctx, `SELECT
		(SELECT count(*) FROM members WHERE app_id = @app AND user_id = @u) AS conversations,
		(SELECT count(*) FROM (SELECT id FROM reports WHERE app_id = @app AND reporter_id = @u AND reporter_id <> ''
			UNION SELECT report_id FROM report_users WHERE app_id = @app AND user_id = @u) r) AS reports,
		(SELECT count(*) FROM user_changes WHERE app_id = @app AND user_id = @u) AS changes,
		(SELECT count(*) FROM users WHERE app_id = @app AND user_id = @u AND name <> '') AS name,
		(SELECT count(*) FROM client_groups WHERE app_id = @app AND creator_id = @u) AS groups,
		(SELECT count(*) FROM notification_settings WHERE app_id = @app AND user_id = @u) AS settings`, cask.Args{"app": app, "u": user})
}

func (s *Store) DeleteUserMarksBefore(ctx context.Context, t time.Time) (int64, error) {
	result, err := s.db.Exec(ctx, "DELETE FROM users WHERE name = '' AND updated_at < @t", cask.Args{"t": t})
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
