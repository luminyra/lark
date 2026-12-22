package persistence

import (
	"context"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/lark/internal/domain/chat"
)

func (s *Store) InsertReaction(ctx context.Context, r chat.Reaction) error {
	_, err := s.db.Exec(ctx, `
		INSERT INTO reactions (conversation_id, seq, user_id, emoji, created_at) VALUES (@c, @seq, @u, @emoji, @at)`,
		cask.Args{"c": r.ConversationID, "seq": r.Seq, "u": r.UserID, "emoji": r.Emoji, "at": r.At})
	return err
}

func (s *Store) DeleteReaction(ctx context.Context, conversation, seq int64, user, emoji string) error {
	_, err := s.db.Exec(ctx, "DELETE FROM reactions WHERE conversation_id = @c AND seq = @seq AND user_id = @u AND emoji = @emoji",
		cask.Args{"c": conversation, "seq": seq, "u": user, "emoji": emoji})
	return err
}

func (s *Store) ReactionCounts(ctx context.Context, user string, messages []chat.Message) ([][]chat.ReactionCount, error) {
	out := make([][]chat.ReactionCount, len(messages))
	if len(messages) == 0 {
		return out, nil
	}
	conversations, seqs := make([]int64, len(messages)), make([]int64, len(messages))
	for i, m := range messages {
		conversations[i], seqs[i] = m.ConversationID, m.Seq
	}
	type count struct {
		At    int64  `db:"at"`
		Emoji string `db:"emoji"`
		Count int    `db:"n"`
		Mine  bool   `db:"mine"`
	}
	rows, err := s.db.List[count](ctx, `
		SELECT p.at, r.emoji, count(*) AS n, bool_or(r.user_id = @u) AS mine
		FROM unnest(ARRAY[@c]::BIGINT[], ARRAY[@seqs]::BIGINT[]) WITH ORDINALITY AS p(c, seq, at)
		JOIN reactions r ON r.conversation_id = p.c AND r.seq = p.seq
		GROUP BY p.at, r.emoji ORDER BY p.at, min(r.id)`, cask.Args{"c": conversations, "seqs": seqs, "u": user})
	for _, r := range rows {
		out[r.At-1] = append(out[r.At-1], chat.ReactionCount{Emoji: r.Emoji, Count: r.Count, Mine: r.Mine})
	}
	return out, err
}

func (s *Store) Reactions(ctx context.Context, conversation, seq int64, emoji string, after int64, limit int) ([]chat.Reaction, error) {
	type reactionPO struct {
		ID        int64     `db:"id"`
		UserID    string    `db:"user_id"`
		Emoji     string    `db:"emoji"`
		CreatedAt time.Time `db:"created_at"`
	}
	where := ""
	if emoji != "" {
		where = " AND emoji = @emoji"
	}
	pos, err := s.db.List[reactionPO](ctx, `
		SELECT id, user_id, emoji, created_at FROM reactions
		WHERE conversation_id = @c AND seq = @seq AND id > @after`+where+`
		ORDER BY id LIMIT @limit`, cask.Args{"c": conversation, "seq": seq, "emoji": emoji, "after": after, "limit": limit})
	out := make([]chat.Reaction, len(pos))
	for i, po := range pos {
		out[i] = chat.Reaction{ID: po.ID, ConversationID: conversation, Seq: seq, UserID: po.UserID, Emoji: po.Emoji, At: po.CreatedAt.UTC()}
	}
	return out, err
}
