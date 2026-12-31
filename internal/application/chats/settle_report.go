package chats

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/luminyra/lark/internal/application/audit"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/writ"
)

// SettleReport closes an open report, for an operator: it dismisses it, or
// recalls its messages, silences members it is against, or both, in one
// transaction. The copies of the messages stay for ReportRules.CopyRetention.
type SettleReport struct {
	Operator
	ReportID int64
	Reason   string
	Settlement
}

// Settlement is what an operator does about a report: Dismiss alone, or
// Recall, Silence or both.
type Settlement struct {
	Dismiss bool
	// Recall recalls the messages that are not recalled yet.
	Recall bool
	// Silence are users the report is against, still members of the group, to
	// silence until Until. Who is silenced for longer already stays so.
	Silence []string
	Until   time.Time
}

// Validate checks the report, the reason and that the settlement is one.
func (c SettleReport) Validate() error {
	if err := checkReport(c.ReportID); err != nil {
		return err
	}
	if err := chat.CheckReason(c.Reason); err != nil {
		return err
	}
	acts := c.Recall || len(c.Silence) > 0
	switch {
	case c.Dismiss == acts:
		return chat.Invalid("dismiss", "either dismiss the report, or recall its messages or silence members")
	case len(c.Silence) > 0 && c.Until.IsZero():
		return chat.Invalid("silence_until", "silence_until is required to silence someone")
	case len(c.Silence) == 0 && !c.Until.IsZero():
		return chat.Invalid("silence_user_ids", "silence_user_ids must say whom to silence")
	}
	return nil
}

type settleReportHandler struct{ s *Service }

// prepare checks that the silence ends in the future, by the server's clock,
// and drops repeated users.
func (h settleReportHandler) prepare(c SettleReport) (SettleReport, error) {
	if len(c.Silence) == 0 {
		return c, nil
	}
	c.Until = c.Until.UTC().Round(time.Microsecond)
	if !c.Until.After(h.s.now()) {
		return c, chat.Invalid("silence_until", "silence_until must be in the future")
	}
	var err error
	c.Silence, err = chat.Users("silence_user_ids", c.Silence, "")
	return c, err
}

func (h settleReportHandler) Handle(ctx context.Context, in SettleReport) (struct{}, error) {
	s := h.s
	r, c, err := s.reported(ctx, in.Operator, in.ReportID)
	if err != nil {
		return struct{}{}, err
	}
	if r.State != chat.ReportOpen {
		return struct{}{}, chat.ErrReportSettled
	}
	attrs := map[string]any{"conversation": strconv.FormatInt(r.ConversationID, 10), "kind": r.Kind}
	r.State = chat.ReportDismissed
	if !in.Dismiss {
		r.State = chat.ReportUpheld
	}
	// Without its conversation, nothing is left to recall.
	if in.Recall && c != nil {
		n, err := s.recallAll(ctx, in.Operator, c, r.Seqs)
		if err != nil {
			return struct{}{}, err
		}
		r.Recalled += n
		attrs["recalled"] = n
	}
	if len(in.Silence) > 0 {
		if err := s.silenceReported(ctx, in, c, &r); err != nil {
			return struct{}{}, err
		}
		attrs["silenced"], attrs["until"] = strings.Join(in.Silence, " "), in.Until.Format(time.RFC3339)
	}
	r.SettledAt, r.SettledBy, r.SettleReason = s.now(), in.ID, in.Reason
	if err := s.o.Store.UpdateReport(ctx, r); err != nil {
		return struct{}{}, err
	}
	writ.Raise(ctx, chat.ReportSettled(r))
	attrs["outcome"] = "dismissed"
	if r.State == chat.ReportUpheld {
		attrs["outcome"] = "upheld"
	}
	return struct{}{}, in.record(ctx, s, audit.SettleReport, audit.Report, r.ID, in.Reason, attrs)
}

// recallAll recalls the messages of c at seqs that are not, and returns how
// many it did.
func (s *Service) recallAll(ctx context.Context, op Operator, c *chat.Conversation, seqs []int64) (int, error) {
	messages, err := s.o.Store.MessagesAt(ctx, c.ID, seqs)
	if err != nil {
		return 0, err
	}
	messages = slices.DeleteFunc(messages, func(m chat.Message) bool { return m.Recalled })
	for _, m := range messages {
		if _, err := s.recall(ctx, op.actor(), c, m); err != nil {
			return 0, err
		}
	}
	return len(messages), nil
}

// silenceReported silences the users that in names, whom r must be against,
// in c, nil once it is gone, and notes it in r.
func (s *Service) silenceReported(ctx context.Context, in SettleReport, c *chat.Conversation, r *chat.Report) error {
	switch {
	case c == nil:
		return chat.ErrNotFound
	case !c.IsGroup():
		return chat.ErrNotGroup
	}
	for _, user := range in.Silence {
		i := r.Against(user)
		if i < 0 {
			return chat.Invalid("silence_user_ids", "silence_user_ids must be users that the report is against")
		}
		target, err := s.operatedMember(ctx, c.ID, user)
		if err != nil {
			return err
		}
		// Another report does not let anyone speak again sooner.
		until := in.Until
		if target.SilencedUntil.After(until) {
			until = target.SilencedUntil
		}
		if _, err := s.silence(ctx, in.actor(), *c, target, until); err != nil {
			return err
		}
		r.Reported[i].SilencedUntil = until
	}
	return nil
}

// SettleReport runs the SettleReport command.
func (s *Service) SettleReport(ctx context.Context, op Operator, report int64, reason string, in Settlement) error {
	_, err := s.cmd.settleReport.Handle(ctx, SettleReport{op, report, reason, in})
	return err
}
