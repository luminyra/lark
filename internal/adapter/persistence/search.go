package persistence

import (
	"context"
	"database/sql"
	"strconv"
	"strings"

	"github.com/luminyra/cask"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/lark/internal/domain/words"
)

// terms returns the terms column of m, as text: NULL when the Store does
// not index, or when no search may find m. A message whose content changes
// loses its old terms either way.
func (s *Store) terms(m chat.Message) sql.NullString {
	if !s.index || !m.Searchable() {
		return sql.NullString{}
	}
	return sql.NullString{String: tsvector(m), Valid: true}
}

// lexeme quotes a term for the input of tsvector and tsquery.
func lexeme(term string) string {
	return "'" + strings.NewReplacer(`'`, `''`, `\`, `\\`).Replace(term) + "'"
}

// tsvector formats the terms of m and its conversation's, whose colon no
// term of a text has.
func tsvector(m chat.Message) string {
	var b strings.Builder
	b.WriteString(lexeme("c:" + strconv.FormatInt(m.ConversationID, 10)))
	for term, positions := range words.Terms(m.Content) {
		b.WriteString(" " + lexeme(term))
		for i, p := range positions {
			b.WriteByte(":,"[min(i, 1)])
			b.WriteString(strconv.Itoa(p))
		}
	}
	return b.String()
}

// tsquery formats phrases that must all match.
func tsquery(phrases [][]string) string {
	parts := make([]string, len(phrases))
	for i, phrase := range phrases {
		terms := make([]string, len(phrase))
		for j, t := range phrase {
			terms[j] = lexeme(t)
		}
		parts[i] = "(" + strings.Join(terms, " <-> ") + ")"
	}
	return strings.Join(parts, " & ")
}

// SearchMessages finds the newest matches of each of the user's
// conversations, by the index of terms alone, and then the newest of them
// all. Adding 0 to a column keeps the planner off its other indexes: it
// cannot tell how many messages a query matches, and would otherwise walk a
// long conversation, or every message by ID, for a rare word.
//
// Who may read what is decided in the same statement, from the rows of
// members as they are.
//
// The planner takes the search of one conversation for costlier than it is
// and would compile the statement, which takes many times longer than
// running it, so the transaction turns that off.
func (s *Store) SearchMessages(ctx context.Context, app, user string, f chats.MessageFilter, limit int) ([]chat.Message, error) {
	args := cask.Args{"app": app, "u": user, "q": tsquery(f.Phrases), "limit": limit}
	in, where := "", ""
	if f.ConversationID != 0 {
		in, args["c"] = " AND me.conversation_id = @c", f.ConversationID
	}
	if f.SenderID != "" {
		where, args["sender"] = where+" AND m.sender_id = @sender", f.SenderID
	}
	if len(f.Kinds) > 0 {
		kinds := make([]int16, len(f.Kinds))
		for i, k := range f.Kinds {
			kinds[i] = int16(k)
		}
		where, args["kinds"] = where+" AND m.kind IN (@kinds)", kinds
	}
	if !f.From.IsZero() {
		where, args["from"] = where+" AND m.created_at >= @from", f.From
	}
	if !f.Until.IsZero() {
		where, args["until"] = where+" AND m.created_at < @until", f.Until
	}
	if f.Before != 0 {
		where, args["before"] = where+" AND m.id + 0 < @before", f.Before
	}
	var pos []messagePO
	err := s.db.Tx(ctx, func(ctx context.Context) error {
		if _, err := s.db.Exec(ctx, "SET LOCAL jit = off"); err != nil {
			return err
		}
		var err error
		pos, err = s.db.List[messagePO](ctx, `
		SELECT `+columns("m", "", strings.Split(messageColumns, ", "))+`
		FROM (
			SELECT hit.id, hit.conversation_id, hit.seq
			FROM members me CROSS JOIN LATERAL (
				SELECT m.id, m.conversation_id, m.seq FROM messages m
				WHERE m.terms @@ (@q::TEXT::TSQUERY && ('''c:' || me.conversation_id || '''')::TSQUERY)
					AND m.conversation_id + 0 = me.conversation_id
					AND m.seq + 0 >= greatest(me.join_seq, me.cleared_through + 1)
					AND NOT m.recalled AND m.kind BETWEEN 1 AND 6`+where+`
				ORDER BY m.id + 0 DESC LIMIT @limit
			) hit
			WHERE me.app_id = @app AND me.user_id = @u`+in+`
			ORDER BY hit.id DESC LIMIT @limit
		) found JOIN messages m ON m.conversation_id = found.conversation_id AND m.seq = found.seq
		ORDER BY m.id DESC`, args)
		return err
	})
	out := make([]chat.Message, len(pos))
	for i, po := range pos {
		out[i] = po.domain()
	}
	return out, err
}

// IndexMessages waits for nobody, so it cannot deadlock with a change that
// holds one of the messages; that change gives the message its terms, or
// the next call does.
func (s *Store) IndexMessages(ctx context.Context, limit int) (int, error) {
	n := 0
	err := s.db.Tx(ctx, func(ctx context.Context) error {
		// The conditions are those of the index messages_unindexed.
		pos, err := s.db.List[messagePO](ctx, "SELECT "+messageColumns+` FROM messages
			WHERE terms IS NULL AND NOT recalled AND kind BETWEEN 1 AND 6
			ORDER BY id DESC LIMIT @limit FOR NO KEY UPDATE SKIP LOCKED`, cask.Args{"limit": limit})
		n = len(pos)
		if err != nil || n == 0 {
			return err
		}
		conversations, seqs, terms := make([]int64, n), make([]int64, n), make([]string, n)
		for i, po := range pos {
			conversations[i], seqs[i], terms[i] = po.ConversationID, po.Seq, tsvector(po.domain())
		}
		_, err = s.db.Exec(ctx, `
			UPDATE messages m SET terms = t.terms::TSVECTOR
			FROM unnest(ARRAY[@c]::BIGINT[], ARRAY[@seqs]::BIGINT[], ARRAY[@terms]::TEXT[]) AS t(c, seq, terms)
			WHERE m.conversation_id = t.c AND m.seq = t.seq`, cask.Args{"c": conversations, "seqs": seqs, "terms": terms})
		return err
	})
	return n, err
}
