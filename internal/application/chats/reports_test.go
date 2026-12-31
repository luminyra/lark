//go:build integration

package chats_test

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/lark/event"
	"github.com/luminyra/lark/internal/adapter/feed"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/writ/writsql"
)

func reporting(o *chats.Options) {
	rules(o).Reports = chats.ReportRules{Enabled: true, Kinds: []string{"spam", "hate"}, CopyRetention: 24 * time.Hour}
}

// say sends a text and returns its seq.
func (fx *fixture) say(t *testing.T, user string, id int64, words string) int64 {
	t.Helper()
	m, _, err := fx.svc.Send(t.Context(), caller(user), chats.SendInput{ConversationID: id, Draft: text(strings.ReplaceAll(words, " ", "-"), words)})
	if err != nil {
		t.Fatal(err)
	}
	return m.Seq
}

func (fx *fixture) report(t *testing.T, user string, id int64, seqs ...int64) int64 {
	t.Helper()
	r, err := fx.svc.ReportMessages(t.Context(), caller(user), chats.ReportInput{ConversationID: id, Seqs: seqs, Kind: "spam", Note: "look at this"})
	if err != nil || r.Duplicate {
		t.Fatal(r, err)
	}
	return r.ID
}

// opened returns what an operator reads of a report: the texts, with "-"
// before those that the members no longer see.
func opened(o chats.OpenedReport) []string {
	var out []string
	for _, m := range o.Messages {
		s := m.Message.SenderID + ":" + m.Message.Content.Text
		if m.Message.Recalled {
			s = "-" + s
		}
		out = append(out, s)
	}
	return out
}

func TestReportMessages(t *testing.T) {
	limit := &limiter{allow: true}
	fx := setup(t, func(o *chats.Options) { reporting(o); o.ReportLimit = limit })
	ctx := t.Context()
	id := team(t, fx)
	first, second, own := fx.say(t, "bob", id, "buy this"), fx.say(t, "alice", id, "and that"), fx.say(t, "carol", id, "stop")

	var r chats.Reported
	fx.faults(t, "ReportMessages", func() (err error) {
		r, err = fx.svc.ReportMessages(ctx, caller("carol"), chats.ReportInput{ConversationID: id, Seqs: []int64{second, first, second}, Kind: "spam", Note: " look "})
		return err
	})
	if r.ID == 0 || r.Duplicate {
		t.Fatalf("reported %+v", r)
	}
	got, err := fx.store.LockReport(ctx, "app", r.ID)
	if err != nil || !slices.Equal(got.Seqs, []int64{first, second}) || got.Note != "look" || got.ReporterID != "carol" || got.ConversationName != "Team" ||
		len(got.Reported) != 2 || got.State != chat.ReportOpen || !got.Copied {
		t.Fatalf("report %+v, %v", got, err)
	}
	if got, err := fx.store.Report(ctx, "app", r.ID); err != nil || got.Note != "" {
		t.Errorf("a report is read with its note: %+v, %v", got, err)
	}
	// The same messages again, in any order, are the same report; others, or
	// those of another reporter, are not.
	again, err := fx.svc.ReportMessages(ctx, caller("carol"), chats.ReportInput{ConversationID: id, Seqs: []int64{first, second}, Kind: "hate"})
	if err != nil || !again.Duplicate || again.ID != r.ID {
		t.Errorf("again: %+v, %v", again, err)
	}
	if fx.report(t, "carol", id, first) == r.ID || fx.report(t, "dave", id, first, second) == r.ID {
		t.Error("another report is the same")
	}
	// Reporting is nothing that the members hear of.
	if m := fx.newest(t, id); m.Seq != own {
		t.Errorf("a report posted %+v", m)
	}

	in := func(seqs ...int64) chats.ReportInput {
		return chats.ReportInput{ConversationID: id, Seqs: seqs, Kind: "spam"}
	}
	refuse := func(name, user string, in chats.ReportInput, want error) {
		t.Helper()
		_, err := fx.svc.ReportMessages(ctx, caller(user), in)
		wantErr(t, name, err, want)
	}
	refuse("an unknown kind", "carol", chats.ReportInput{ConversationID: id, Seqs: []int64{first}, Kind: "rude"}, chat.ErrInvalid)
	refuse("one's own", "carol", in(first, own), chat.ErrNotReportable)
	refuse("a system message", "carol", in(1), chat.ErrNotReportable)
	refuse("a message to come", "carol", in(first, 99), chat.ErrMessageNotFound)
	refuse("a stranger", "zed", in(first), chat.ErrNotMember)
	refuse("no conversation", "carol", chats.ReportInput{ConversationID: 999, Seqs: []int64{1}, Kind: "spam"}, chat.ErrNotFound)
	if _, err := fx.svc.AddMembers(ctx, caller("alice"), id, []string{"erin"}); err != nil {
		t.Fatal(err)
	}
	refuse("from before one joined", "erin", in(first), chat.ErrMessageNotFound)
	if _, err := fx.svc.ClearHistory(ctx, caller("carol"), id, first); err != nil {
		t.Fatal(err)
	}
	refuse("what one cleared", "carol", in(first), chat.ErrMessageNotFound)
	if _, err := fx.svc.Recall(ctx, caller("alice"), id, second); err != nil {
		t.Fatal(err)
	}
	refuse("a recalled one", "dave", in(second), chat.ErrNotReportable)
	limit.allow = false
	refuse("too many", "dave", in(first), chat.ErrRateLimited)
	refuse("an invalid one, which costs nothing", "dave", chats.ReportInput{ConversationID: id, Seqs: []int64{first}, Kind: "rude"}, chat.ErrInvalid)

	off := setup(t, nil)
	id = team(t, off)
	first = off.say(t, "bob", id, "x")
	_, err = off.svc.ReportMessages(ctx, caller("carol"), in(first))
	wantErr(t, "with reports off", err, chat.ErrReportsOff)
}

// Two devices that report the same at once make one report.
func TestConcurrentReports(t *testing.T) {
	fx := setup(t, reporting)
	id := team(t, fx)
	seq := fx.say(t, "bob", id, "x")
	var wg sync.WaitGroup
	results := make([]chats.Reported, 8)
	for i := range results {
		wg.Go(func() {
			var err error
			if results[i], err = fx.svc.ReportMessages(t.Context(), caller("carol"), chats.ReportInput{ConversationID: id, Seqs: []int64{seq}, Kind: "spam"}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	fresh := 0
	for _, r := range results {
		if r.ID != results[0].ID {
			t.Errorf("another report: %+v", results)
		}
		if !r.Duplicate {
			fresh++
		}
	}
	if fresh != 1 {
		t.Errorf("%d are new", fresh)
	}
}

// TestCopiesOutliveMessages checks that operators read what was reported as
// it was, after an edit, a recall and the end of the group, and until the
// copies expire; and that they read nothing else.
func TestCopiesOutliveMessages(t *testing.T) {
	clk := newClock()
	fx := setup(t, func(o *chats.Options) { reporting(o); o.Now = clk.now })
	ctx := t.Context()
	id := team(t, fx)
	key := strings.Join([]string{"app", "1", "x"}, "/")
	first, secret, second := fx.say(t, "bob", id, "buy this"), fx.say(t, "bob", id, "my secret"), fx.say(t, "alice", id, "and that")
	image, _, err := fx.svc.Send(ctx, caller("bob"), chats.SendInput{ConversationID: id, ClientMsgID: "i", Kind: chat.Image, Content: chat.Content{Attachment: &chat.Attachment{Key: key, ThumbnailKey: key + "t"}}})
	if err != nil {
		t.Fatal(err)
	}
	report := fx.report(t, "carol", id, first, second, image.Seq)

	if _, err := fx.svc.Edit(ctx, caller("bob"), id, first, chats.EditInput{Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.svc.Recall(ctx, caller("alice"), id, second); err != nil {
		t.Fatal(err)
	}
	var o chats.OpenedReport
	fx.faults(t, "OpenReport", func() (err error) { o, err = fx.svc.OpenReport(ctx, root, report); return err })
	if got := opened(o); !slices.Equal(got, []string{"bob:buy this", "-alice:and that", "bob:"}) || o.Note != "look at this" {
		t.Errorf("opened %q %q", got, o.Note)
	}
	if m := o.Messages[2]; m.AttachmentURL != "https://bucket/"+key || m.ThumbnailURL != "https://bucket/"+key+"t" || m.URLExpires.IsZero() || o.Messages[0].AttachmentURL != "" {
		t.Errorf("downloads %+v", m)
	}
	for _, m := range o.Messages {
		if m.Message.Seq == secret || strings.Contains(m.Message.Content.Text, "secret") {
			t.Error("opened a message that nobody reported")
		}
	}
	_, err = fx.svc.OpenReport(ctx, chats.Operator{App: "other", ID: "root"}, report)
	wantErr(t, "a report of another app", err, chat.ErrReportNotFound)
	wantErr(t, "recall what was not reported", fx.svc.RecallReported(ctx, root, report, secret, "why"), chat.ErrMessageNotFound)

	if err := fx.svc.OperatorDisband(ctx, root, id, "why"); err != nil {
		t.Fatal(err)
	}
	if o, err = fx.svc.OpenReport(ctx, root, report); err != nil || !slices.Equal(opened(o), []string{"-bob:buy this", "-alice:and that", "-bob:"}) {
		t.Errorf("after the group: %q, %v", opened(o), err)
	}
	wantErr(t, "recall in a group that is gone", fx.svc.RecallReported(ctx, root, report, first, "why"), chat.ErrMessageNotFound)
	wantErr(t, "silence in a group that is gone",
		fx.svc.SettleReport(ctx, root, report, "why", chats.Settlement{Silence: []string{"bob"}, Until: clk.now().Add(time.Hour)}), chat.ErrNotFound)

	// An open report keeps its copies, however old.
	if n, err := fx.store.DeleteReportCopiesBefore(ctx, "app", clk.now().Add(1000*time.Hour)); err != nil || n != 0 {
		t.Errorf("deleted %d of open reports, %v", n, err)
	}
	if err := fx.svc.SettleReport(ctx, root, report, "gone anyway", chats.Settlement{Dismiss: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.svc.OpenReport(ctx, root, report); err != nil {
		t.Errorf("just settled: %v", err)
	}
	// Past their time they are not read, whether or not they are deleted yet.
	clk.advance(24 * time.Hour)
	_, err = fx.svc.OpenReport(ctx, root, report)
	wantErr(t, "expired", err, chat.ErrReportExpired)
	if copies, err := fx.store.ReportCopies(ctx, report); err != nil || len(copies) != 3 {
		t.Fatalf("%d copies, %v", len(copies), err)
	}
	if n, err := fx.store.DeleteReportCopiesBefore(ctx, "app", clk.now()); err != nil || n != 1 {
		t.Errorf("deleted %d, %v", n, err)
	}
	copies, err := fx.store.ReportCopies(ctx, report)
	r, rerr := fx.store.LockReport(ctx, "app", report)
	if err != nil || rerr != nil || len(copies) != 0 || r.Copied || r.Note != "" || len(r.Reported) != 2 {
		t.Errorf("after the retention: %d copies, %+v, %v %v", len(copies), r, err, rerr)
	}
	if err := fx.svc.Housekeep(ctx); err != nil {
		t.Error(err)
	}
}

func TestSettleReports(t *testing.T) {
	fx := setup(t, reporting)
	ctx := t.Context()
	id := team(t, fx)
	until := time.Now().Add(time.Hour).UTC().Round(time.Microsecond)
	first, second := fx.say(t, "bob", id, "buy this"), fx.say(t, "alice", id, "and that")

	dismissed := fx.report(t, "carol", id, first)
	fx.faults(t, "dismiss", func() error {
		return fx.svc.SettleReport(ctx, root, dismissed, "a joke", chats.Settlement{Dismiss: true})
	})
	r, err := fx.store.Report(ctx, "app", dismissed)
	if err != nil || r.State != chat.ReportDismissed || r.SettledBy != "root" || r.SettleReason != "a joke" || r.SettledAt.IsZero() || r.Recalled != 0 {
		t.Errorf("dismissed %+v, %v", r, err)
	}
	wantErr(t, "settle twice", fx.svc.SettleReport(ctx, root, dismissed, "why", chats.Settlement{Recall: true}), chat.ErrReportSettled)
	// Once settled, the same messages can be reported again.
	upheld := fx.report(t, "carol", id, first, second)
	if again := fx.report(t, "carol", id, first); again == dismissed {
		t.Error("a settled report was found again")
	}

	settle := chats.Settlement{Recall: true, Silence: []string{"bob", "alice", "bob"}, Until: until}
	wantErr(t, "silence someone else", fx.svc.SettleReport(ctx, root, upheld, "why", chats.Settlement{Recall: true, Silence: []string{"dave"}, Until: until}), chat.ErrInvalid)
	wantErr(t, "in the past", fx.svc.SettleReport(ctx, root, upheld, "why", chats.Settlement{Silence: []string{"bob"}, Until: until.Add(-48 * time.Hour)}), chat.ErrInvalid)
	if m, err := fx.store.Message(ctx, id, first); err != nil || m.Recalled {
		t.Errorf("a refused settlement recalled the message: %v", err)
	}
	fx.faults(t, "recall one", func() error { return fx.svc.RecallReported(ctx, root, upheld, first, "at once") })
	if m := fx.newest(t, id); m.Kind != chat.Recall || m.SenderID != "" || m.TargetSeq != first {
		t.Errorf("recalled with %+v", m)
	}
	wantErr(t, "recall twice", fx.svc.RecallReported(ctx, root, upheld, first, "why"), chat.ErrNotRecallable)
	fx.faults(t, "uphold", func() error { return fx.svc.SettleReport(ctx, root, upheld, "fraud", settle) })
	r, err = fx.store.Report(ctx, "app", upheld)
	if err != nil || r.State != chat.ReportUpheld || r.Recalled != 2 || len(r.Reported) != 2 || !r.Reported[0].SilencedUntil.Equal(until) || !r.Reported[1].SilencedUntil.Equal(until) {
		t.Errorf("upheld %+v, %v", r, err)
	}
	for _, seq := range []int64{first, second} {
		if m, err := fx.store.Message(ctx, id, seq); err != nil || !m.Recalled || m.Content.Text != "" {
			t.Errorf("message %d is there: %+v, %v", seq, m, err)
		}
	}
	for _, user := range []string{"alice", "bob"} {
		if m, err := fx.store.Member(ctx, id, user); err != nil || !m.SilencedUntil.Equal(until) {
			t.Errorf("%s: %+v, %v", user, m, err)
		}
	}

	// In a direct conversation messages can be recalled, and nobody silenced.
	d, err := fx.svc.CreateDirect(ctx, caller("carol"), "dave")
	if err != nil {
		t.Fatal(err)
	}
	direct := fx.report(t, "carol", d.Conversation.ID, fx.say(t, "dave", d.Conversation.ID, "psst"))
	wantErr(t, "silence in a direct conversation", fx.svc.SettleReport(ctx, root, direct, "why", chats.Settlement{Silence: []string{"dave"}, Until: until}), chat.ErrNotGroup)
	if err := fx.svc.SettleReport(ctx, root, direct, "spam", chats.Settlement{Recall: true}); err != nil {
		t.Error(err)
	}
	// Neither the audit log nor a change without its record.
	for _, line := range fx.trail(t) {
		if strings.Contains(line, "buy this") || strings.Contains(line, "psst") || strings.Contains(line, "look at this") {
			t.Errorf("the audit log quotes a message: %q", line)
		}
	}
	if got := fx.trail(t); len(got) != 4 {
		t.Errorf("audit log %q", got)
	}
}

// Another report makes a silence longer, and never shorter.
func TestSettlementsKeepLongerSilences(t *testing.T) {
	fx := setup(t, reporting)
	ctx := t.Context()
	id := team(t, fx)
	seq := fx.say(t, "bob", id, "buy this")
	day := func(n int) time.Time {
		return time.Now().Add(time.Duration(n) * 24 * time.Hour).UTC().Round(time.Microsecond)
	}
	month, week, year := day(30), day(7), day(365)
	for _, next := range []struct {
		reporter    string
		asked, want time.Time
	}{{"carol", month, month}, {"dave", week, month}, {"alice", year, year}} {
		report := fx.report(t, next.reporter, id, seq)
		if err := fx.svc.SettleReport(ctx, root, report, "why", chats.Settlement{Silence: []string{"bob"}, Until: next.asked}); err != nil {
			t.Fatal(err)
		}
		if m, err := fx.store.Member(ctx, id, "bob"); err != nil || !m.SilencedUntil.Equal(next.want) {
			t.Errorf("silenced until %v, want %v, %v", m.SilencedUntil, next.want, err)
		}
		if r, err := fx.store.Report(ctx, "app", report); err != nil || !r.Reported[0].SilencedUntil.Equal(next.want) {
			t.Errorf("the report says %+v, want %v, %v", r.Reported, next.want, err)
		}
	}
}

// Of two operators who settle a report at once, one does.
func TestConcurrentSettlements(t *testing.T) {
	fx := setup(t, reporting)
	id := team(t, fx)
	report := fx.report(t, "carol", id, fx.say(t, "bob", id, "x"))
	var wg sync.WaitGroup
	errs := make([]error, 6)
	for i := range errs {
		wg.Go(func() {
			errs[i] = fx.svc.SettleReport(t.Context(), root, report, "why", chats.Settlement{Dismiss: i%2 == 0, Recall: i%2 == 1})
		})
	}
	wg.Wait()
	settled := 0
	for _, err := range errs {
		if err == nil {
			settled++
		} else if !errors.Is(err, chat.ErrReportSettled) {
			t.Error(err)
		}
	}
	if settled != 1 || len(fx.trail(t)) != 1 {
		t.Errorf("settled %d times, recorded %q", settled, fx.trail(t))
	}
}

// TestReportsOfDeletedUsers deletes a reporter and a reported user.
func TestReportsOfDeletedUsers(t *testing.T) {
	fx := setup(t, reporting)
	ctx := t.Context()
	id := team(t, fx)
	first, second := fx.say(t, "bob", id, "buy this"), fx.say(t, "dave", id, "and that")
	open, settled := fx.report(t, "carol", id, first, second), fx.report(t, "alice", id, first, second)
	if err := fx.svc.SettleReport(ctx, root, settled, "why", chats.Settlement{Dismiss: true}); err != nil {
		t.Fatal(err)
	}
	fx.faults(t, "UserDeleted", func() error { return fx.svc.UserDeleted(ctx, "app", "bob", time.Now()) })
	// What is kept of a deleted user is the evidence of an open report,
	// without their ID.
	o, err := fx.svc.OpenReport(ctx, root, open)
	if err != nil || !slices.Equal(opened(o), []string{":buy this", "dave:and that"}) {
		t.Errorf("open: %q, %v", opened(o), err)
	}
	if o, err = fx.svc.OpenReport(ctx, root, settled); err != nil || !slices.Equal(opened(o), []string{"dave:and that"}) {
		t.Errorf("settled: %q, %v", opened(o), err)
	}
	for _, report := range []int64{open, settled} {
		if r, err := fx.store.Report(ctx, "app", report); err != nil || r.Against("bob") >= 0 || len(r.Reported) != 1 {
			t.Errorf("report %+v, %v", r, err)
		}
	}
	if err := fx.svc.UserDeleted(ctx, "app", "carol", time.Now()); err != nil {
		t.Fatal(err)
	}
	if r, err := fx.store.LockReport(ctx, "app", open); err != nil || r.ReporterID != "" || r.Note != "" || r.State != chat.ReportOpen {
		t.Errorf("without its reporter: %+v, %v", r, err)
	}
	// Settling it deletes what was left of bob's.
	if err := fx.svc.SettleReport(ctx, root, open, "why", chats.Settlement{Recall: true}); err != nil {
		t.Fatal(err)
	}
	if o, err = fx.svc.OpenReport(ctx, root, open); err != nil || !slices.Equal(opened(o), []string{"-dave:and that"}) {
		t.Errorf("settled at last: %q, %v", opened(o), err)
	}
}

// TestFeedReports checks what other backends hear of a report: who and how
// many, and nothing of what anyone wrote.
func TestFeedReports(t *testing.T) {
	fx := setupFeed(t, true)
	ctx := t.Context()
	fx.reports(t)
	id := team(t, fx.fixture)
	seq := fx.say(t, "bob", id, "buy this")
	fx.relay(t, 0) // what came before
	report := fx.report(t, "carol", id, seq)
	if err := fx.svc.SettleReport(ctx, root, report, "clearly fraud", chats.Settlement{Silence: []string{"bob"}, Until: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	msgs := fx.relay(t, 2)
	if len(msgs) != 2 {
		t.Fatalf("%d events", len(msgs))
	}
	for i, want := range []event.Type{event.ReportCreated, event.ReportSettled} {
		if body := string(msgs[i].Payload); strings.Contains(body, "buy") || strings.Contains(body, "look") || strings.Contains(body, "fraud") {
			t.Errorf("the event says too much: %s", body)
		}
		m, err := event.Decode[event.ReportData]("e", msgs[i].Payload)
		d := m.Data
		if err != nil || m.Type != want || d.ReportID != report || d.ConversationID != id || d.ReporterID != "carol" || !slices.Equal(d.UserIDs, []string{"bob"}) || d.MessageCount != 1 || d.Kind != "spam" {
			t.Errorf("event %+v, %v", m, err)
		}
		if i == 0 && (d.UserID != "carol" || d.Outcome != "") || i == 1 && (d.UserID != "" || d.Outcome != event.Upheld || !slices.Equal(d.SilencedIDs, []string{"bob"})) {
			t.Errorf("event %+v", d)
		}
	}
}

// reports replaces the service of a feedFixture with one that has reports.
func (fx *feedFixture) reports(t *testing.T) {
	t.Helper()
	o := chats.Options{
		Store: fx.store, IDs: &ids{f: fx.f}, Events: fx.events, Apps: serving(), Audit: newRecorder(t, fx.db, fx.f),
		Commit: writsql.Commit(fx.db, fx.box, feed.Mapper{Content: true}.Map, writsql.WithoutHeaders()),
	}
	reporting(&o)
	var err error
	if fx.svc, err = chats.New(o); err != nil {
		t.Fatal(err)
	}
}
