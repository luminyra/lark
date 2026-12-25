package persistence

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/lark/internal/application/console"
	"github.com/luminyra/lark/internal/domain/chat"
)

var _ console.Store = (*Store)(nil)

// filters collects the conditions of a query and their arguments.
type filters struct {
	where []string
	args  cask.Args
}

func (f *filters) add(clause, name string, value any) {
	f.where = append(f.where, clause)
	f.args[name] = value
}

func (f *filters) String() string { return strings.Join(f.where, " AND ") }

// planned runs fn, whose queries filter by what an operator chose, in a
// transaction that plans each for its values. The driver prepares statements,
// and a plan for any value would read an index of all reports to find the few
// of a rare kind.
func (s *Store) planned(ctx context.Context, fn func(ctx context.Context) error) error {
	return s.db.Tx(ctx, func(ctx context.Context) error {
		if _, err := s.db.Exec(ctx, "SET LOCAL plan_cache_mode = force_custom_plan"); err != nil {
			return err
		}
		return fn(ctx)
	})
}

// isGroup is the condition of the indexes of groups, which are partial. It
// holds no parameter, for the planner to know that they fit.
const isGroup = "c.type = 2"

// afterName ends the range of the names that begin with a prefix: no
// character sorts after it.
const afterName = "\U0010FFFF"

// maxNamed is how many groups of a name are sorted by their age.
const maxNamed = 5000

// Groups finds the groups of a name that few have in the index of names, and
// sorts them. Of a name that many have, such as one letter, the newest are
// soon met by walking down from the newest group. The planner cannot tell the
// two apart, so the query says which it is.
func (s *Store) Groups(ctx context.Context, q console.GroupQuery) (out []chat.Conversation, err error) {
	err = s.planned(ctx, func(ctx context.Context) error {
		out, err = s.groups(ctx, q)
		return err
	})
	return out, err
}

func (s *Store) groups(ctx context.Context, q console.GroupQuery) ([]chat.Conversation, error) {
	f := filters{where: []string{isGroup, "c.app_id = @app"}, args: cask.Args{"app": q.App, "limit": q.Limit}}
	if q.NamePrefix != "" {
		// A range, and not LIKE, whose pattern an index only serves when the
		// planner knows it.
		const named = `SELECT c.id FROM conversations c WHERE ` + isGroup + ` AND c.app_id = @app
			AND lower(c.name) ~>=~ lower(@prefix::TEXT) AND lower(c.name) ~<~ (lower(@prefix::TEXT) || @end::TEXT) LIMIT @named`
		f.args["prefix"], f.args["end"], f.args["named"] = q.NamePrefix, afterName, maxNamed+1
		n, err := s.db.Get[int](ctx, "SELECT count(*) FROM ("+named+") x", cask.Args{"app": q.App, "prefix": q.NamePrefix, "end": afterName, "named": maxNamed + 1})
		if err != nil || n == 0 {
			return nil, err
		}
		if n <= maxNamed {
			f.where = append(f.where, "c.id IN ("+named+")")
		} else {
			delete(f.args, "end")
			delete(f.args, "named")
			f.where = append(f.where, "left(lower(c.name), char_length(lower(@prefix::TEXT))) = lower(@prefix::TEXT)")
		}
	}
	if q.Owner != "" {
		f.add("c.owner_id = @owner", "owner", q.Owner)
	}
	if q.Member != "" {
		f.add("c.id IN (SELECT conversation_id FROM members WHERE app_id = @app AND user_id = @member)", "member", q.Member)
	}
	switch q.State {
	case console.OpenGroup:
		f.where = append(f.where, "NOT c.silence_all")
	case console.SilencedGroup:
		f.where = append(f.where, "c.silence_all")
	}
	if q.Before > 0 {
		f.add("c.id < @before", "before", q.Before)
	}
	pos, err := s.db.List[conversationPO](ctx, "SELECT "+conversationColumns+" FROM conversations c WHERE "+f.String()+" ORDER BY c.id DESC LIMIT @limit", f.args)
	out := make([]chat.Conversation, len(pos))
	for i, po := range pos {
		out[i] = po.domain()
	}
	return out, err
}

func (s *Store) Group(ctx context.Context, app string, id int64) (chat.Conversation, error) {
	c, err := s.Conversation(ctx, app, id)
	if err == nil && !c.IsGroup() {
		return chat.Conversation{}, chat.ErrNotFound
	}
	return c, err
}

func (s *Store) SilencedMembers(ctx context.Context, conversation int64) (int, error) {
	return s.db.Get[int](ctx, "SELECT count(*) FROM members WHERE conversation_id = @c AND silenced_until > now()", cask.Args{"c": conversation})
}

func (s *Store) CountGroups(ctx context.Context, app string, limit int) (int, error) {
	return s.db.Get[int](ctx, "SELECT count(*) FROM (SELECT FROM conversations c WHERE "+isGroup+" AND c.app_id = @app LIMIT @limit) x",
		cask.Args{"app": app, "limit": limit})
}

// reportFilters are the conditions of q but for its page.
func reportFilters(q console.ReportQuery) filters {
	f := filters{where: []string{"app_id = @app"}, args: cask.Args{"app": q.App, "limit": q.Limit}}
	if q.State != 0 {
		f.add("state = @state", "state", int16(q.State))
	}
	if q.Kind != "" {
		f.add("kind = @kind", "kind", q.Kind)
	}
	if q.Reporter != "" {
		f.add("reporter_id = @reporter AND reporter_id <> ''", "reporter", q.Reporter)
	}
	if q.Reported != "" {
		f.add("id IN (SELECT report_id FROM report_users WHERE app_id = @app AND user_id = @reported)", "reported", q.Reported)
	}
	if q.Conversation != 0 {
		f.add("conversation_id = @c", "c", q.Conversation)
	}
	return f
}

func (s *Store) Reports(ctx context.Context, q console.ReportQuery) ([]chat.Report, error) {
	f := reportFilters(q)
	order, past := "id DESC", "id < @past"
	if q.OldestFirst {
		order, past = "id", "id > @past"
	}
	if q.Past > 0 {
		f.add(past, "past", q.Past)
	}
	var out []chat.Report
	err := s.planned(ctx, func(ctx context.Context) error {
		pos, err := s.db.List[reportPO](ctx, "SELECT "+reportColumns+" FROM reports WHERE "+f.String()+" ORDER BY "+order+" LIMIT @limit", f.args)
		if err != nil {
			return err
		}
		out, err = s.reports(ctx, pos)
		return err
	})
	return out, err
}

func (s *Store) CountReports(ctx context.Context, q console.ReportQuery) (int, error) {
	f := reportFilters(q)
	n := 0
	err := s.planned(ctx, func(ctx context.Context) (err error) {
		n, err = s.db.Get[int](ctx, "SELECT count(*) FROM (SELECT FROM reports WHERE "+f.String()+" LIMIT @limit) x", f.args)
		return err
	})
	return n, err
}

// standings reads a user's memberships of groups.
func (s *Store) standings(ctx context.Context, where, order string, args cask.Args) ([]console.Standing, error) {
	type row struct {
		C conversationPO `db:"c"`
		M memberPO       `db:"m"`
	}
	rows, err := s.db.List[row](ctx, `
		SELECT `+columns("c", "c__", conversationNames)+`, `+columns("m", "m__", memberNames)+`
		FROM members m JOIN conversations c ON c.id = m.conversation_id
		WHERE m.app_id = @app AND m.user_id = @u AND `+isGroup+where+` ORDER BY `+order+` LIMIT @limit`, args)
	out := make([]console.Standing, len(rows))
	for i, r := range rows {
		out[i] = console.Standing{Conversation: r.C.domain(), Member: r.M.domain()}
	}
	return out, err
}

func (s *Store) UserGroups(ctx context.Context, app, user string, before int64, limit int) ([]console.Standing, error) {
	where, args := "", cask.Args{"app": app, "u": user, "limit": limit}
	if before > 0 {
		where, args["before"] = " AND c.id < @before", before
	}
	return s.standings(ctx, where, "c.id DESC", args)
}

func (s *Store) Silences(ctx context.Context, app, user string, limit int) ([]console.Standing, error) {
	return s.standings(ctx, " AND m.silenced_until > now()", "m.silenced_until DESC, c.id DESC", cask.Args{"app": app, "u": user, "limit": limit})
}

// CountConversations reads up to twice limit memberships, so that a user in
// very many conversations costs no more than that.
func (s *Store) CountConversations(ctx context.Context, app, user string, limit int) (groups, direct int, err error) {
	type counts struct {
		Groups int `db:"groups"`
		Direct int `db:"direct"`
	}
	n, err := s.db.Get[counts](ctx, `
		SELECT count(*) FILTER (WHERE c.type = 2) AS groups, count(*) FILTER (WHERE c.type = 1) AS direct
		FROM (SELECT conversation_id FROM members WHERE app_id = @app AND user_id = @u LIMIT 2 * @limit::INT) m
		JOIN conversations c ON c.id = m.conversation_id`, cask.Args{"app": app, "u": user, "limit": limit})
	return n.Groups, n.Direct, err
}

func (s *Store) Names(ctx context.Context, app string, users []string) (map[string]string, error) {
	type row struct {
		User string `db:"user_id"`
		Name string `db:"name"`
	}
	rows, err := s.db.List[row](ctx, "SELECT user_id, name FROM users WHERE app_id = @app AND user_id IN (@users)", cask.Args{"app": app, "users": users})
	names := make(map[string]string, len(rows))
	for _, r := range rows {
		names[r.User] = r.Name
	}
	return names, err
}

type progressPO struct {
	Through int64      `db:"counted_through"`
	Until   *time.Time `db:"counted_until"`
}

func (s *Store) MessageDays(ctx context.Context, app string, since time.Time) (map[time.Time]int64, time.Time, error) {
	type row struct {
		Day      time.Time `db:"day"`
		Messages int64     `db:"messages"`
	}
	progress, err := s.db.Get[progressPO](ctx, "SELECT counted_through, counted_until FROM message_days_progress")
	if err != nil {
		return nil, time.Time{}, err
	}
	rows, err := s.db.List[row](ctx, "SELECT day, messages FROM message_days WHERE app_id = @app AND day >= @since::DATE", cask.Args{"app": app, "since": since.Format(time.DateOnly)})
	days := make(map[time.Time]int64, len(rows))
	for _, r := range rows {
		days[r.Day.UTC()] = r.Messages
	}
	if progress.Until == nil {
		return days, time.Time{}, err
	}
	return days, progress.Until.UTC(), err
}

// CountMessages holds the row of the progress while it counts, so that the
// replicas take turns and each message is counted once: what it adds commits
// with how far it came.
func (s *Store) CountMessages(ctx context.Context, first, until int64, at, keep time.Time, limit int) (int, error) {
	n := 0
	err := s.db.Tx(ctx, func(ctx context.Context) error {
		n = 0
		progress, err := s.db.Get[progressPO](ctx, "SELECT counted_through, counted_until FROM message_days_progress FOR UPDATE SKIP LOCKED")
		if errors.Is(err, cask.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		type batchPO struct {
			Count int   `db:"n"`
			Last  int64 `db:"last"`
		}
		// Messages of an earlier day than first are not counted: with the
		// console off for longer, they are skipped.
		batch, err := s.db.Get[batchPO](ctx, `
			WITH batch AS MATERIALIZED (
				SELECT id, conversation_id, kind, created_at FROM messages WHERE id > @after AND id < @until ORDER BY id LIMIT @limit
			), added AS (
				INSERT INTO message_days (app_id, day, messages)
				SELECT c.app_id, (b.created_at AT TIME ZONE 'UTC')::DATE, count(*)
				FROM batch b JOIN conversations c ON c.id = b.conversation_id WHERE b.kind BETWEEN @text AND @custom GROUP BY 1, 2
				ON CONFLICT (app_id, day) DO UPDATE SET messages = message_days.messages + excluded.messages
			)
			SELECT count(*) AS n, coalesce(max(id), 0) AS last FROM batch`, cask.Args{
			"after": max(progress.Through, first-1), "until": until, "limit": limit, "text": int16(chat.Text), "custom": int16(chat.Custom),
		})
		if err != nil {
			return err
		}
		n = batch.Count
		through, done := batch.Last, progress.Until
		if n < limit {
			through, done = max(progress.Through, until-1), &at
		}
		if _, err := s.db.Exec(ctx, "UPDATE message_days_progress SET counted_through = @through, counted_until = @until", cask.Args{"through": through, "until": done}); err != nil {
			return err
		}
		_, err = s.db.Exec(ctx, "DELETE FROM message_days WHERE day < @keep::DATE", cask.Args{"keep": keep.Format(time.DateOnly)})
		return err
	})
	return n, err
}
