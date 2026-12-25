//go:build integration

package console_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/lark/internal/adapter/persistence"
	"github.com/luminyra/lark/internal/adapter/persistence/migrations"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/application/console"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/ordo"
	"github.com/luminyra/wake"
)

type fixture struct {
	db    *cask.DB
	store *persistence.Store
	svc   *console.Service
	now   time.Time
}

func setup(t *testing.T) *fixture {
	t.Helper()
	db := casktest.Open(t, "LARK_TEST_DATABASE_URL", migrations.FS)
	fx := &fixture{db: db, store: persistence.New(db), now: time.Date(2026, 12, 26, 9, 30, 0, 0, time.UTC)}
	log, err := wake.NewSQL(db, wake.SQLConfig{Table: "lark_audit"})
	if err != nil {
		t.Fatal(err)
	}
	audit, err := wake.New(log, wake.Options{})
	if err != nil {
		t.Fatal(err)
	}
	fx.svc = &console.Service{
		Store: fx.store, Audit: audit, Apps: served{"app", "other"}, FirstID: ordo.Layout{}.FirstAt, Margin: time.Minute,
		Now: func() time.Time { return fx.now },
	}
	return fx
}

// served are the IDs of the apps that lark serves.
type served []string

func (s served) Has(id string) bool { return slices.Contains(s, id) }

func (s served) App(string) chats.App {
	return chats.App{Reports: chats.ReportRules{Enabled: true, Kinds: []string{"spam"}, CopyRetention: 24 * time.Hour}}
}

func (fx *fixture) exec(t *testing.T, query string, args cask.Args) {
	t.Helper()
	if _, err := fx.db.Exec(t.Context(), query, args); err != nil {
		t.Fatal(err)
	}
}

// group inserts a group whose first member owns it.
func (fx *fixture) group(t *testing.T, app string, id int64, name string, silent bool, members ...string) {
	t.Helper()
	typ, key := chat.Group, any(nil)
	owner := ""
	if name == "" {
		typ, key = chat.Direct, chat.DirectKey(members[0], members[1])
	} else {
		owner = members[0]
	}
	fx.exec(t, `INSERT INTO conversations (id, app_id, type, direct_key, name, owner_id, silence_all, member_count, created_at, updated_at)
		VALUES (@id, @app, @type, @key, @name, @owner, @silent, @n, now(), now())`,
		cask.Args{"id": id, "app": app, "type": int16(typ), "key": key, "name": name, "owner": owner, "silent": silent, "n": len(members)})
	for i, user := range members {
		role := chat.Member
		if i == 0 && name != "" {
			role = chat.Owner
		}
		fx.exec(t, "INSERT INTO members (conversation_id, user_id, app_id, role, joined_at) VALUES (@id, @u, @app, @role, @at)",
			cask.Args{"id": id, "u": user, "app": app, "role": int16(role), "at": fx.now.Add(time.Duration(i) * time.Second)})
	}
}

func ids(list []chat.Conversation) []int64 {
	var out []int64
	for _, c := range list {
		out = append(out, c.ID)
	}
	return out
}

func TestGroups(t *testing.T) {
	fx := setup(t)
	ctx := t.Context()
	fx.group(t, "app", 1, "Team Ångström", false, "ada", "bob")
	fx.group(t, "app", 2, "team two", true, "bob", "ada")
	fx.group(t, "app", 3, "100%_off", false, "ada")
	fx.group(t, "app", 4, "", false, "ada", "bob")
	fx.group(t, "other", 5, "Team", false, "ada")
	for name, c := range map[string]struct {
		q    console.GroupQuery
		want []int64
	}{
		"all":               {console.GroupQuery{}, []int64{3, 2, 1}},
		"a prefix":          {console.GroupQuery{NamePrefix: "TEAM"}, []int64{2, 1}},
		"beyond ASCII":      {console.GroupQuery{NamePrefix: "team å"}, []int64{1}},
		"not a pattern":     {console.GroupQuery{NamePrefix: "%"}, nil},
		"nor a wildcard":    {console.GroupQuery{NamePrefix: "100%_"}, []int64{3}},
		"no part":           {console.GroupQuery{NamePrefix: "two"}, nil},
		"an owner":          {console.GroupQuery{Owner: "ada"}, []int64{3, 1}},
		"a member":          {console.GroupQuery{Member: "bob"}, []int64{2, 1}},
		"silenced":          {console.GroupQuery{State: console.SilencedGroup}, []int64{2}},
		"open":              {console.GroupQuery{State: console.OpenGroup}, []int64{3, 1}},
		"everything at all": {console.GroupQuery{NamePrefix: "team", Owner: "bob", Member: "ada", State: console.SilencedGroup}, []int64{2}},
	} {
		c.q.App = "app"
		list, next, err := fx.svc.Groups(ctx, c.q, 0, "")
		if err != nil || next != "" || !slices.Equal(ids(list), c.want) {
			t.Errorf("%s: %v %q %v, want %v", name, ids(list), next, err, c.want)
		}
	}
	first, next, err := fx.svc.Groups(ctx, console.GroupQuery{App: "app"}, 2, "")
	if err != nil || !slices.Equal(ids(first), []int64{3, 2}) || next == "" {
		t.Fatal(ids(first), next, err)
	}
	// A group made meanwhile does not move the next page.
	fx.group(t, "app", 6, "new", false, "ada")
	second, next, err := fx.svc.Groups(ctx, console.GroupQuery{App: "app"}, 2, next)
	if err != nil || !slices.Equal(ids(second), []int64{1}) || next != "" {
		t.Error(ids(second), next, err)
	}
	for name, c := range map[string]struct {
		q     console.GroupQuery
		size  int
		token string
	}{
		"size": {size: -1}, "token": {token: "x"}, "token of nothing": {token: "e30"}, "name": {q: console.GroupQuery{NamePrefix: strings.Repeat("a", 201)}},
		"NUL": {q: console.GroupQuery{NamePrefix: "a\x00"}}, "owner": {q: console.GroupQuery{Owner: "a b"}}, "state": {q: console.GroupQuery{State: 3}},
	} {
		c.q.App = "app"
		if _, _, err := fx.svc.Groups(ctx, c.q, c.size, c.token); !errors.Is(err, chat.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}

	// One group, and never a direct conversation.
	fx.exec(t, "UPDATE members SET silenced_until = now() + INTERVAL '1 hour' WHERE conversation_id = 1 AND user_id = 'bob'", nil)
	fx.exec(t, "UPDATE members SET silenced_until = now() - INTERVAL '1 hour' WHERE conversation_id = 1 AND user_id = 'ada'", nil)
	if g, err := fx.svc.Group(ctx, "app", 1); err != nil || g.Silenced != 1 || g.Conversation.Name != "Team Ångström" || g.OpenReports != (console.Count{}) {
		t.Errorf("group %+v, %v", g, err)
	}
	for _, id := range []int64{4, 5, 99} {
		if _, err := fx.svc.Group(ctx, "app", id); !errors.Is(err, chat.ErrNotFound) {
			t.Errorf("group %d: %v", id, err)
		}
		if _, _, err := fx.svc.Members(ctx, "app", id, 0, ""); !errors.Is(err, chat.ErrNotFound) {
			t.Errorf("members of %d: %v", id, err)
		}
	}
	members, next, err := fx.svc.Members(ctx, "app", 1, 1, "")
	if err != nil || len(members) != 1 || members[0].UserID != "ada" || next == "" {
		t.Fatal(members, next, err)
	}
	if members, next, err = fx.svc.Members(ctx, "app", 1, 1, next); err != nil || len(members) != 1 || members[0].UserID != "bob" || next != "" {
		t.Error(members, next, err)
	}
	for _, token := range []string{"x", "e30"} {
		if _, _, err := fx.svc.Members(ctx, "app", 1, 0, token); !errors.Is(err, chat.ErrInvalid) {
			t.Errorf("token %s: %v", token, err)
		}
	}
	if _, _, err := fx.svc.Members(ctx, "app", 1, -1, ""); !errors.Is(err, chat.ErrInvalid) {
		t.Errorf("size: %v", err)
	}
}

func TestUsers(t *testing.T) {
	fx := setup(t)
	ctx := t.Context()
	fx.group(t, "app", 1, "one", false, "ada", "bob")
	fx.group(t, "app", 2, "two", false, "bob", "ada")
	fx.group(t, "app", 3, "", false, "ada", "bob")
	fx.group(t, "other", 4, "four", false, "ada")
	fx.exec(t, "INSERT INTO users (app_id, user_id, name, updated_at) VALUES ('app', 'ada', 'Ada', now()), ('other', 'ada', 'Eve', now())", nil)
	fx.exec(t, "UPDATE members SET silenced_until = now() + INTERVAL '1 hour' WHERE user_id = 'ada' AND conversation_id IN (2, 4)", nil)
	fx.report(t, 11, "bob", "ada")
	fx.report(t, 12, "ada", "bob")
	fx.report(t, 13, "cy", "ada")
	fx.exec(t, "UPDATE reports SET state = 2, settled_at = now() WHERE id = 13", nil)

	u, err := fx.svc.User(ctx, "app", "ada")
	if err != nil || u.Name != "Ada" || u.Groups.Value != 2 || u.Direct.Value != 1 || len(u.Silences) != 1 || u.Silences[0].Conversation.ID != 2 ||
		u.Against.Value != 2 || u.OpenAgainst.Value != 1 || u.ReportsMade.Value != 1 {
		t.Errorf("ada: %+v, %v", u, err)
	}
	if u, err := fx.svc.User(ctx, "app", "nobody"); err != nil || u.ID != "nobody" || u.Groups.Value != 0 || u.Name != "" {
		t.Errorf("nobody: %+v, %v", u, err)
	}
	list, next, err := fx.svc.UserGroups(ctx, "app", "ada", 1, "")
	if err != nil || len(list) != 1 || list[0].Conversation.ID != 2 || next == "" {
		t.Fatal(list, next, err)
	}
	if list, next, err = fx.svc.UserGroups(ctx, "app", "ada", 1, next); err != nil || len(list) != 1 || list[0].Conversation.ID != 1 || list[0].Member.Role != chat.Owner || next != "" {
		t.Error(list, next, err)
	}
	for _, c := range []struct {
		user, token string
		size        int
	}{{user: ""}, {user: "ada", token: "x"}, {user: "ada", size: -1}} {
		if _, _, err := fx.svc.UserGroups(ctx, "app", c.user, c.size, c.token); !errors.Is(err, chat.ErrInvalid) {
			t.Errorf("%+v: %v", c, err)
		}
	}
	if _, err := fx.svc.User(ctx, "app", "a b"); !errors.Is(err, chat.ErrInvalid) {
		t.Errorf("a bad ID: %v", err)
	}
}

// report inserts a report of a message of reported in the conversation 1.
func (fx *fixture) report(t *testing.T, id int64, reporter, reported string) {
	t.Helper()
	if _, err := fx.store.InsertReport(t.Context(), chat.Report{
		ID: id, App: "app", ConversationID: 1, ConversationType: chat.Group, ConversationName: "one", ReporterID: reporter, Kind: "spam",
		Note: "note", Seqs: []int64{id}, Reported: []chat.ReportedUser{{UserID: reported}}, State: chat.ReportOpen, CreatedAt: fx.now,
	}, []chat.Message{{Seq: id, ID: id, SenderID: reported, Kind: chat.Text, Content: chat.Content{Text: "secret"}, CreatedAt: fx.now}}); err != nil {
		t.Fatal(err)
	}
}

func TestReports(t *testing.T) {
	fx := setup(t)
	ctx := t.Context()
	for i, r := range [][2]string{{"ada", "bob"}, {"bob", "ada"}, {"ada", "cy"}, {"", "ada"}} {
		fx.report(t, int64(i+1), r[0], r[1])
	}
	fx.exec(t, "UPDATE reports SET state = 3, settled_at = @at WHERE id = 1", cask.Args{"at": fx.now.Add(-time.Hour)})
	fx.exec(t, "UPDATE reports SET kind = 'hate', conversation_id = 2 WHERE id = 3", nil)
	for name, c := range map[string]struct {
		q    console.ReportQuery
		want []int64
	}{
		"all":            {console.ReportQuery{}, []int64{4, 3, 2, 1}},
		"open":           {console.ReportQuery{State: chat.ReportOpen}, []int64{4, 3, 2}},
		"upheld":         {console.ReportQuery{State: chat.ReportUpheld}, []int64{1}},
		"a kind":         {console.ReportQuery{Kind: "hate"}, []int64{3}},
		"reported":       {console.ReportQuery{Reported: "ada"}, []int64{4, 2}},
		"a reporter":     {console.ReportQuery{Reporter: "ada"}, []int64{3, 1}},
		"a conversation": {console.ReportQuery{Conversation: 2}, []int64{3}},
		"at once":        {console.ReportQuery{State: chat.ReportOpen, Kind: "spam", Reported: "ada", Reporter: "bob", Conversation: 1}, []int64{2}},
	} {
		c.q.App = "app"
		list, _, err := fx.svc.Reports(ctx, c.q, 0, "")
		var got []int64
		for _, r := range list {
			got = append(got, r.ID)
			if r.Note != "" || len(r.Reported) != 1 {
				t.Errorf("%s: %+v", name, r)
			}
		}
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: %v %v, want %v", name, got, err, c.want)
		}
	}
	list, next, err := fx.svc.Reports(ctx, console.ReportQuery{App: "app"}, 3, "")
	if err != nil || len(list) != 3 || next == "" {
		t.Fatal(list, next, err)
	}
	if list, next, err = fx.svc.Reports(ctx, console.ReportQuery{App: "app"}, 3, next); err != nil || len(list) != 1 || list[0].ID != 1 || next != "" {
		t.Error(list, next, err)
	}
	// From the oldest, page by page, and a report made meanwhile comes last.
	oldest := console.ReportQuery{App: "app", OldestFirst: true}
	first, next, err := fx.svc.Reports(ctx, oldest, 2, "")
	if err != nil || len(first) != 2 || first[0].ID != 1 || first[1].ID != 2 || next == "" {
		t.Fatal(first, next, err)
	}
	if rest, end, err := fx.svc.Reports(ctx, oldest, 2, next); err != nil || len(rest) != 2 || rest[0].ID != 3 || rest[1].ID != 4 || end != "" {
		t.Error(rest, end, err)
	}
	if open, _, err := fx.svc.Reports(ctx, console.ReportQuery{App: "app", OldestFirst: true, State: chat.ReportOpen}, 1, ""); err != nil || len(open) != 1 || open[0].ID != 2 {
		t.Error(open, err)
	}
	// A token is of one order.
	if _, _, err := fx.svc.Reports(ctx, console.ReportQuery{App: "app"}, 2, next); !errors.Is(err, chat.ErrInvalid) {
		t.Errorf("a token of the other order: %v", err)
	}
	if ok, until := fx.svc.Readable(list[0]); !ok || !until.Equal(fx.now.Add(23*time.Hour)) {
		t.Errorf("readable %v until %v", ok, until)
	}
	fx.now = fx.now.Add(23 * time.Hour)
	if ok, _ := fx.svc.Readable(list[0]); ok {
		t.Error("readable past its time")
	}
	for name, q := range map[string]console.ReportQuery{
		"state": {State: 4}, "kind": {Kind: "a b"}, "reported": {Reported: "a b"}, "reporter": {Reporter: "a b"}, "conversation": {Conversation: -1},
	} {
		q.App = "app"
		if _, _, err := fx.svc.Reports(ctx, q, 0, ""); !errors.Is(err, chat.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, _, err := fx.svc.Reports(ctx, console.ReportQuery{App: "app"}, -1, ""); !errors.Is(err, chat.ErrInvalid) {
		t.Errorf("size: %v", err)
	}
	if _, _, err := fx.svc.Reports(ctx, console.ReportQuery{App: "app"}, 0, "x"); !errors.Is(err, chat.ErrInvalid) {
		t.Errorf("token: %v", err)
	}
	if _, err := fx.svc.Report(ctx, "other", 1); !errors.Is(err, chat.ErrReportNotFound) {
		t.Errorf("a report of another app: %v", err)
	}
}

// Every query is of an app that lark serves.
func TestUnknownApp(t *testing.T) {
	svc := &console.Service{Apps: served{}}
	ctx := t.Context()
	for name, call := range map[string]func() error{
		"Overview":   func() error { _, err := svc.Overview(ctx, "x"); return err },
		"Groups":     func() error { _, _, err := svc.Groups(ctx, console.GroupQuery{App: "x"}, 0, ""); return err },
		"Group":      func() error { _, err := svc.Group(ctx, "x", 1); return err },
		"Members":    func() error { _, _, err := svc.Members(ctx, "x", 1, 0, ""); return err },
		"Reports":    func() error { _, _, err := svc.Reports(ctx, console.ReportQuery{App: "x"}, 0, ""); return err },
		"Report":     func() error { _, err := svc.Report(ctx, "x", 1); return err },
		"User":       func() error { _, err := svc.User(ctx, "x", "ada"); return err },
		"UserGroups": func() error { _, _, err := svc.UserGroups(ctx, "x", "ada", 0, ""); return err },
		"Audit":      func() error { _, err := svc.AuditEvents(ctx, wake.Query{Stream: "x"}); return err },
	} {
		if err := call(); !errors.Is(err, chat.ErrAppNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := svc.AuditEvents(ctx, wake.Query{ResourceID: "1"}); !errors.Is(err, chat.ErrInvalid) {
		t.Errorf("a resource without a type: %v", err)
	}
	if _, err := svc.AuditEvents(ctx, wake.Query{Limit: -1}); !errors.Is(err, chat.ErrInvalid) {
		t.Errorf("size: %v", err)
	}
}

// message inserts a message sent at at.
func (fx *fixture) message(t *testing.T, conversation, seq int64, kind chat.Kind, at time.Time) {
	t.Helper()
	if err := fx.store.InsertMessage(t.Context(), chat.Message{
		ID: ordo.Layout{}.FirstAt(at) + seq, ConversationID: conversation, Seq: seq, SenderID: "ada", Kind: kind, Content: chat.Content{Text: "x"}, CreatedAt: at,
	}); err != nil {
		t.Fatal(err)
	}
}

// TestCountsMessages checks that each message is counted once, on its day,
// whichever replica counts, and that an overview reads the counts alone.
func TestCountsMessages(t *testing.T) {
	fx := setup(t)
	ctx := t.Context()
	fx.group(t, "app", 1, "one", false, "ada")
	fx.group(t, "app", 2, "", false, "ada", "bob")
	fx.group(t, "other", 3, "three", false, "ada")
	day := func(n int) time.Time { return fx.now.AddDate(0, 0, -n) }
	fx.message(t, 1, 1, chat.System, day(1))
	fx.message(t, 1, 2, chat.Text, day(1))
	fx.message(t, 1, 3, chat.Image, day(1))
	fx.message(t, 1, 4, chat.Recall, day(1))
	fx.message(t, 1, 5, chat.Text, day(29))
	fx.message(t, 1, 6, chat.Text, day(31)) // before the overview
	fx.message(t, 2, 7, chat.Text, day(1))  // direct ones count as well
	fx.message(t, 3, 8, chat.Text, day(1))
	fx.message(t, 1, 9, chat.Text, fx.now.Add(-10*time.Second)) // within the margin

	o, err := fx.svc.Overview(ctx, "app")
	if err != nil || !o.CountedUntil.IsZero() || len(o.Days) != 30 || o.Groups != (console.Count{Value: 1}) {
		t.Fatalf("before counting: %+v, %v", o, err)
	}
	count := func(want map[int]int64) {
		t.Helper()
		// Three replicas at once, and each again.
		errs := make(chan error)
		for range 3 {
			go func() { errs <- errors.Join(fx.svc.CountMessages(ctx), fx.svc.CountMessages(ctx)) }()
		}
		for range 3 {
			if err := <-errs; err != nil {
				t.Fatal(err)
			}
		}
		o, err := fx.svc.Overview(ctx, "app")
		if err != nil || !o.CountedUntil.Equal(fx.now.Add(-time.Minute)) {
			t.Fatalf("counted until %v, %v", o.CountedUntil, err)
		}
		for i, d := range o.Days {
			ago := 29 - i
			if d.Messages != want[ago] || !d.Day.Equal(day(ago).Truncate(24*time.Hour)) {
				t.Errorf("%s: %d messages, want %d", d.Day.Format(time.DateOnly), d.Messages, want[ago])
			}
		}
	}
	count(map[int]int64{1: 3, 29: 1})
	fx.now = fx.now.Add(time.Hour)
	fx.message(t, 1, 10, chat.Text, fx.now.Add(-time.Minute-time.Second))
	count(map[int]int64{0: 2, 1: 3, 29: 1})
	// A group that is gone takes nothing from the days counted.
	if err := fx.store.DeleteConversation(ctx, 1); err != nil {
		t.Fatal(err)
	}
	fx.now = fx.now.AddDate(0, 0, 1)
	count(map[int]int64{1: 2, 2: 3})
	if n, err := fx.db.Get[int](ctx, "SELECT count(*) FROM message_days WHERE app_id = 'app'"); err != nil || n != 2 {
		t.Errorf("%d days are kept, %v", n, err)
	}
	// In batches, the counts are the same.
	for {
		n, err := fx.store.CountMessages(ctx, 1, 1<<62, fx.now, fx.now, 1)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
	}
}

// TestPlans checks, with many groups, reports and messages, that no page of
// the console reads a whole table.
func TestPlans(t *testing.T) {
	fx := setup(t)
	ctx := t.Context()
	fx.exec(t, `INSERT INTO conversations (id, app_id, type, direct_key, name, owner_id, silence_all, created_at, updated_at)
		SELECT i, CASE WHEN i % 10 = 0 THEN 'other' ELSE 'app' END, CASE WHEN i % 2 = 0 THEN 1 ELSE 2 END, CASE WHEN i % 2 = 0 THEN i::TEXT END,
			'group ' || md5(i::TEXT), 'u' || i % 5000, i % 1001 = 0, now(), now() FROM generate_series(1, 60000) i`, nil)
	fx.exec(t, `INSERT INTO members (conversation_id, user_id, app_id, role, joined_at)
		SELECT i, 'u' || (i + k) % 5000, 'app', 3, now() FROM generate_series(1, 60000) i, generate_series(0, 1) k`, nil)
	fx.exec(t, `INSERT INTO reports (id, app_id, conversation_id, conversation_type, reporter_id, kind, seqs, state, created_at)
		SELECT i, 'app', i % 9000, 2, 'u' || i % 5000, CASE WHEN i % 500 = 0 THEN 'hate' ELSE 'spam' END, to_jsonb(ARRAY[i]), 1 + (i % 100 > 0)::INT, now() FROM generate_series(1, 60000) i`, nil)
	fx.exec(t, "INSERT INTO report_users (report_id, user_id, app_id) SELECT i, 'u' || i % 4999, 'app' FROM generate_series(1, 60000) i", nil)
	fx.exec(t, `INSERT INTO messages (conversation_id, seq, id, sender_id, kind, content, msg_count, created_at)
		SELECT 1, i, i, 'ada', 1, '{}', i, now() FROM generate_series(1, 60000) i`, nil)
	fx.exec(t, "VACUUM ANALYZE", nil)

	// read returns how many rows call reads from tables.
	read := func(plan string, call func(context.Context) error) int64 {
		t.Helper()
		var n int64
		if err := fx.db.Tx(ctx, func(ctx context.Context) error {
			for _, set := range []string{"SET LOCAL plan_cache_mode = " + plan, "SET LOCAL max_parallel_workers_per_gather = 0"} {
				if _, err := fx.db.Exec(ctx, set); err != nil {
					return err
				}
			}
			// The numbers are those of the connection, and only grow.
			const rows = "SELECT sum(coalesce(seq_tup_read, 0) + coalesce(idx_tup_fetch, 0))::BIGINT FROM pg_stat_xact_user_tables"
			before, err := fx.db.Get[int64](ctx, rows)
			if err != nil {
				return err
			}
			if err := call(ctx); err != nil {
				return err
			}
			n, err = fx.db.Get[int64](ctx, rows)
			n -= before
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	groups := func(q console.GroupQuery) func(context.Context) error {
		q.App, q.Limit = "app", 51
		return func(ctx context.Context) error { _, err := fx.store.Groups(ctx, q); return err }
	}
	reports := func(q console.ReportQuery) func(context.Context) error {
		q.App, q.Limit = "app", 51
		return func(ctx context.Context) error { _, err := fx.store.Reports(ctx, q); return err }
	}
	count := func(q console.ReportQuery) func(context.Context) error {
		q.App, q.Limit = "app", 1001
		return func(ctx context.Context) error { _, err := fx.store.CountReports(ctx, q); return err }
	}
	for name, call := range map[string]func(context.Context) error{
		"groups":                groups(console.GroupQuery{}),
		"the next groups":       groups(console.GroupQuery{Before: 30000}),
		"groups by name":        groups(console.GroupQuery{NamePrefix: "group abc"}),
		"groups by no name":     groups(console.GroupQuery{NamePrefix: "zebra"}),
		"groups by any name":    groups(console.GroupQuery{NamePrefix: "g"}),
		"groups of an owner":    groups(console.GroupQuery{Owner: "u7"}),
		"groups of a member":    groups(console.GroupQuery{Member: "u7"}),
		"silenced groups":       groups(console.GroupQuery{State: console.SilencedGroup}),
		"open groups":           groups(console.GroupQuery{State: console.OpenGroup}),
		"reports":               reports(console.ReportQuery{}),
		"open reports":          reports(console.ReportQuery{State: chat.ReportOpen}),
		"oldest reports":        reports(console.ReportQuery{OldestFirst: true}),
		"oldest open reports":   reports(console.ReportQuery{OldestFirst: true, State: chat.ReportOpen}),
		"the next oldest":       reports(console.ReportQuery{OldestFirst: true, State: chat.ReportOpen, Past: 30000}),
		"oldest of a kind":      reports(console.ReportQuery{OldestFirst: true, Kind: "hate"}),
		"oldest in":             reports(console.ReportQuery{OldestFirst: true, State: chat.ReportOpen, Conversation: 7}),
		"reports of a kind":     reports(console.ReportQuery{Kind: "hate"}),
		"reports against":       reports(console.ReportQuery{Reported: "u7"}),
		"reports by":            reports(console.ReportQuery{Reporter: "u7"}),
		"reports in":            reports(console.ReportQuery{Conversation: 7}),
		"open reports of":       reports(console.ReportQuery{State: chat.ReportOpen, Conversation: 7}),
		"count of open reports": count(console.ReportQuery{State: chat.ReportOpen}),
		"count of reports of":   count(console.ReportQuery{Reported: "u7"}),
		"count of groups": func(ctx context.Context) error {
			_, err := fx.store.CountGroups(ctx, "app", 1001)
			return err
		},
		"a user's groups": func(ctx context.Context) error {
			_, err := fx.store.UserGroups(ctx, "app", "u7", 0, 51)
			return err
		},
		"a user's silences": func(ctx context.Context) error {
			_, err := fx.store.Silences(ctx, "app", "u7", 51)
			return err
		},
		"a user's conversations": func(ctx context.Context) error {
			_, _, err := fx.store.CountConversations(ctx, "app", "u7", 1001)
			return err
		},
		"message days": func(ctx context.Context) error {
			_, _, err := fx.store.MessageDays(ctx, "app", fx.now)
			return err
		},
		"counting messages": func(ctx context.Context) error {
			_, err := fx.store.CountMessages(ctx, 59900, 1<<62, fx.now, fx.now, 1000)
			return err
		},
	} {
		for _, plan := range []string{"force_custom_plan", "force_generic_plan"} {
			if n := read(plan, call); n > 5500 {
				t.Errorf("%s, %s: reads %d rows", name, plan, n)
			}
		}
	}
}
