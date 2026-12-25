package persistence

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/lark/internal/domain/chat"
)

func (s *Store) MessagesAt(ctx context.Context, conversation int64, seqs []int64) ([]chat.Message, error) {
	pos, err := s.db.List[messagePO](ctx, "SELECT "+visibleMessageColumns+" FROM messages WHERE conversation_id = @c AND seq IN (@seqs) ORDER BY seq",
		cask.Args{"c": conversation, "seqs": seqs})
	out := make([]chat.Message, len(pos))
	for i, po := range pos {
		out[i] = po.domain()
	}
	return out, err
}

type reportPO struct {
	ID               int64              `db:"id"`
	App              string             `db:"app_id"`
	ConversationID   int64              `db:"conversation_id"`
	ConversationType int16              `db:"conversation_type"`
	ConversationName string             `db:"conversation_name"`
	ReporterID       string             `db:"reporter_id"`
	Kind             string             `db:"kind"`
	Note             string             `db:"note"`
	Seqs             cask.JSON[[]int64] `db:"seqs"`
	State            int16              `db:"state"`
	Copied           bool               `db:"copied"`
	Recalled         int                `db:"recalled"`
	CreatedAt        time.Time          `db:"created_at"`
	SettledAt        sql.NullTime       `db:"settled_at"`
	SettledBy        string             `db:"settled_by"`
	SettleReason     string             `db:"settle_reason"`
}

// openReportColumns are those of a report with its note, which only opening
// it shows; reportColumns leave the note empty.
const (
	openReportColumns = "id, app_id, conversation_id, conversation_type, conversation_name, reporter_id, kind, note" + restReportColumns
	reportColumns     = "id, app_id, conversation_id, conversation_type, conversation_name, reporter_id, kind, '' AS note" + restReportColumns
	restReportColumns = ", seqs, state, copied, recalled, created_at, settled_at, settled_by, settle_reason"
)

func (po reportPO) domain() chat.Report {
	r := chat.Report{
		ID: po.ID, App: po.App, ConversationID: po.ConversationID, ConversationType: chat.Enum[chat.ConversationType](po.ConversationType),
		ConversationName: po.ConversationName, ReporterID: po.ReporterID, Kind: po.Kind, Note: po.Note, Seqs: po.Seqs.V,
		State: chat.Enum[chat.ReportState](po.State), Copied: po.Copied, Recalled: po.Recalled, CreatedAt: po.CreatedAt.UTC(),
		SettledBy: po.SettledBy, SettleReason: po.SettleReason,
	}
	if po.SettledAt.Valid {
		r.SettledAt = po.SettledAt.Time.UTC()
	}
	return r
}

// reports returns the reports of pos with the users they are against, which
// one query reads whatever their number.
func (s *Store) reports(ctx context.Context, pos []reportPO) ([]chat.Report, error) {
	out, ids, at := make([]chat.Report, len(pos)), make([]int64, len(pos)), make(map[int64]int, len(pos))
	if len(pos) == 0 {
		return out, nil
	}
	for i, po := range pos {
		out[i], ids[i], at[po.ID] = po.domain(), po.ID, i
	}
	type userPO struct {
		Report        int64        `db:"report_id"`
		User          string       `db:"user_id"`
		SilencedUntil sql.NullTime `db:"silenced_until"`
	}
	users, err := s.db.List[userPO](ctx, "SELECT report_id, user_id, silenced_until FROM report_users WHERE report_id IN (@ids) ORDER BY report_id, user_id",
		cask.Args{"ids": ids})
	for _, u := range users {
		r := &out[at[u.Report]]
		reported := chat.ReportedUser{UserID: u.User}
		if u.SilencedUntil.Valid {
			reported.SilencedUntil = u.SilencedUntil.Time.UTC()
		}
		r.Reported = append(r.Reported, reported)
	}
	return out, err
}

func (s *Store) report(ctx context.Context, columns, app string, id int64, lock string) (chat.Report, error) {
	po, err := s.db.Get[reportPO](ctx, "SELECT "+columns+" FROM reports WHERE id = @id AND app_id = @app"+lock, cask.Args{"id": id, "app": app})
	if errors.Is(err, cask.ErrNotFound) {
		return chat.Report{}, chat.ErrReportNotFound
	}
	if err != nil {
		return chat.Report{}, err
	}
	reports, err := s.reports(ctx, []reportPO{po})
	return reports[0], err
}

// Report reads a report without its note.
func (s *Store) Report(ctx context.Context, app string, id int64) (chat.Report, error) {
	return s.report(ctx, reportColumns, app, id, "")
}

func (s *Store) LockReport(ctx context.Context, app string, id int64) (chat.Report, error) {
	return s.report(ctx, openReportColumns, app, id, " FOR UPDATE")
}

// InsertReport waits for a transaction that reports the same messages for the
// same reporter, and then sees its report. The update of an open report that
// is there changes nothing but returns it.
func (s *Store) InsertReport(ctx context.Context, r chat.Report, messages []chat.Message) (int64, error) {
	id := r.ID
	err := s.db.Tx(ctx, func(ctx context.Context) error {
		var err error
		id, err = s.db.Get[int64](ctx, `
			INSERT INTO reports (id, app_id, conversation_id, conversation_type, conversation_name, reporter_id, kind, note, seqs, state, created_at)
			VALUES (@id, @app, @c, @type, @name, @reporter, @kind, @note, @seqs, @open, @created)
			ON CONFLICT (app_id, conversation_id, reporter_id, seqs) WHERE state = 1 AND reporter_id <> '' DO UPDATE SET kind = reports.kind
			RETURNING id`, cask.Args{
			"id": r.ID, "app": r.App, "c": r.ConversationID, "type": int16(r.ConversationType), "name": r.ConversationName, "reporter": r.ReporterID,
			"kind": r.Kind, "note": r.Note, "seqs": cask.JSON[[]int64]{V: r.Seqs}, "open": int16(chat.ReportOpen), "created": r.CreatedAt,
		})
		if err != nil || id != r.ID {
			return err
		}
		if err := insertRows(ctx, s.db, "report_users (report_id, user_id, app_id)", r.Reported, func(u chat.ReportedUser) []any {
			return []any{r.ID, u.UserID, r.App}
		}); err != nil {
			return err
		}
		return insertRows(ctx, s.db, "report_messages (report_id, seq, message_id, sender_id, kind, content, edited_at, created_at)", messages, func(m chat.Message) []any {
			return []any{r.ID, m.Seq, m.ID, m.SenderID, int16(m.Kind), cask.JSON[chat.Content]{V: m.Content}, sql.NullTime{Time: m.EditedAt, Valid: !m.EditedAt.IsZero()}, m.CreatedAt}
		})
	})
	return id, err
}

func (s *Store) ReportCopies(ctx context.Context, id int64) ([]chat.Message, error) {
	pos, err := s.db.List[messagePO](ctx, `
		SELECT r.conversation_id, m.seq, m.message_id AS id, m.sender_id, m.kind, NULL::TEXT AS client_msg_id, m.content, 0::BIGINT AS target_seq,
			0::BIGINT AS reply_to_seq, 0::BIGINT AS stream_id, 0::BIGINT AS msg_count, false AS recalled, m.edited_at, m.created_at
		FROM report_messages m JOIN reports r ON r.id = m.report_id WHERE m.report_id = @id ORDER BY m.seq`, cask.Args{"id": id})
	out := make([]chat.Message, len(pos))
	for i, po := range pos {
		out[i] = po.domain()
	}
	return out, err
}

func (s *Store) UpdateReport(ctx context.Context, r chat.Report) error {
	return s.db.Tx(ctx, func(ctx context.Context) error {
		if _, err := s.db.Exec(ctx, `
			UPDATE reports SET state = @state, recalled = @recalled, settled_at = @at, settled_by = @by, settle_reason = @reason WHERE id = @id`, cask.Args{
			"id": r.ID, "state": int16(r.State), "recalled": r.Recalled, "at": sql.NullTime{Time: r.SettledAt, Valid: !r.SettledAt.IsZero()},
			"by": r.SettledBy, "reason": r.SettleReason,
		}); err != nil {
			return err
		}
		if r.State == chat.ReportOpen {
			return nil
		}
		for _, u := range r.Reported {
			if u.SilencedUntil.IsZero() {
				continue
			}
			if _, err := s.db.Exec(ctx, "UPDATE report_users SET silenced_until = @until WHERE report_id = @id AND user_id = @u",
				cask.Args{"id": r.ID, "u": u.UserID, "until": u.SilencedUntil}); err != nil {
				return err
			}
		}
		_, err := s.db.Exec(ctx, "DELETE FROM report_messages WHERE report_id = @id AND sender_id = ''", cask.Args{"id": r.ID})
		return err
	})
}

// ForgetReports locks the reports first, in the order of their IDs, so that
// none is settled meanwhile.
func (s *Store) ForgetReports(ctx context.Context, app, user string) error {
	return s.db.Tx(ctx, func(ctx context.Context) error {
		args := cask.Args{"app": app, "u": user, "open": int16(chat.ReportOpen)}
		type lockedPO struct {
			ID   int64 `db:"id"`
			Open bool  `db:"open"`
		}
		locked, err := s.db.List[lockedPO](ctx, `
			SELECT id, state = @open AS open FROM reports
			WHERE id IN (
				SELECT id FROM reports WHERE app_id = @app AND reporter_id = @u AND reporter_id <> ''
				UNION SELECT report_id FROM report_users WHERE app_id = @app AND user_id = @u)
			ORDER BY id FOR UPDATE`, args)
		if err != nil {
			return err
		}
		if _, err := s.db.Exec(ctx, "UPDATE reports SET reporter_id = '', note = '' WHERE app_id = @app AND reporter_id = @u AND reporter_id <> ''", args); err != nil {
			return err
		}
		for chunk := range slices.Chunk(locked, 1000) {
			var open, settled []int64
			for _, r := range chunk {
				if r.Open {
					open = append(open, r.ID)
				} else {
					settled = append(settled, r.ID)
				}
			}
			if len(open) > 0 {
				if _, err := s.db.Exec(ctx, "UPDATE report_messages SET sender_id = '' WHERE report_id IN (@ids) AND sender_id = @u", cask.Args{"ids": open, "u": user}); err != nil {
					return err
				}
			}
			if len(settled) > 0 {
				if _, err := s.db.Exec(ctx, "DELETE FROM report_messages WHERE report_id IN (@ids) AND sender_id = @u", cask.Args{"ids": settled, "u": user}); err != nil {
					return err
				}
			}
		}
		_, err = s.db.Exec(ctx, "DELETE FROM report_users WHERE app_id = @app AND user_id = @u", args)
		return err
	})
}

func (s *Store) DeleteReportCopiesBefore(ctx context.Context, app string, t time.Time) (int64, error) {
	const batch = 1000
	var total int64
	for {
		var ids []int64
		err := s.db.Tx(ctx, func(ctx context.Context) error {
			var err error
			ids, err = s.db.List[int64](ctx, `
				UPDATE reports SET copied = false, note = '' WHERE id IN (
					SELECT id FROM reports WHERE app_id = @app AND copied AND settled_at < @t ORDER BY settled_at LIMIT @batch FOR UPDATE SKIP LOCKED)
				RETURNING id`, cask.Args{"app": app, "t": t, "batch": batch})
			if err != nil || len(ids) == 0 {
				return err
			}
			_, err = s.db.Exec(ctx, "DELETE FROM report_messages WHERE report_id IN (@ids)", cask.Args{"ids": ids})
			return err
		})
		if err != nil {
			return total, err
		}
		total += int64(len(ids))
		if len(ids) < batch {
			return total, nil
		}
	}
}
