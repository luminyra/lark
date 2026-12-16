package persistence

import (
	"context"
	"database/sql"

	"github.com/luminyra/cask"
	"github.com/luminyra/lark/internal/domain/chat"
)

// Summaries reads the summaries of views, which are one user's, in two
// queries whatever their number: the last message each member may read,
// and the unread messages that mention them.
func (s *Store) Summaries(ctx context.Context, views []chat.View) ([]chat.Summary, error) {
	out := make([]chat.Summary, len(views))
	if len(views) == 0 {
		return out, nil
	}
	ids := make([]int64, len(views))
	floors := make([]int64, len(views))
	reads := make([]int64, len(views))
	at := make(map[int64]int, len(views))
	for i, v := range views {
		ids[i], floors[i], reads[i] = v.Conversation.ID, v.Member.Floor(), v.Member.ReadSeq
		at[v.Conversation.ID] = i
	}
	args := cask.Args{"ids": ids, "floors": floors, "reads": reads, "u": views[0].Member.UserID,
		"first": int16(chat.Text), "last": int16(chat.Custom)}
	// Each lateral walks a conversation's messages down from the newest by
	// the primary key, stopping at the first that counts.
	last, err := s.db.List[messagePO](ctx, `
		SELECT l.* FROM unnest(ARRAY[@ids]::BIGINT[], ARRAY[@floors]::BIGINT[]) AS p(c, floor)
		CROSS JOIN LATERAL (
			SELECT `+messageColumns+` FROM messages
			WHERE conversation_id = p.c AND seq >= p.floor AND kind BETWEEN @first AND @last AND NOT recalled
			ORDER BY seq DESC LIMIT 1
		) l`, args)
	if err != nil {
		return nil, err
	}
	for _, po := range last {
		m := po.domain()
		out[at[m.ConversationID]].Last = &m
	}
	type mentions struct {
		ID    int64         `db:"c"`
		Count int64         `db:"n"`
		First sql.NullInt64 `db:"first"`
	}
	// Unread is after the read position and the floor; a message that
	// mentions the user both ways is one row, counted once.
	rows, err := s.db.List[mentions](ctx, `
		SELECT p.c, count(m.seq) AS n, min(m.seq) AS first
		FROM unnest(ARRAY[@ids]::BIGINT[], ARRAY[@floors]::BIGINT[], ARRAY[@reads]::BIGINT[]) AS p(c, floor, read)
		LEFT JOIN messages m ON m.conversation_id = p.c AND m.seq > greatest(p.read, p.floor - 1)
			AND m.kind BETWEEN @first AND @last AND NOT m.recalled AND m.sender_id <> @u
			AND (m.content->'mentions' @> jsonb_build_array(@u::TEXT) OR coalesce((m.content->>'mention_all')::BOOLEAN, false))
		GROUP BY p.c`, args)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[at[r.ID]].Mentions, out[at[r.ID]].FirstMention = r.Count, r.First.Int64
	}
	return out, nil
}
