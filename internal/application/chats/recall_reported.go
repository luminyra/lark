package chats

import (
	"context"
	"errors"
	"slices"
	"strconv"

	"github.com/luminyra/lark/internal/application/audit"
	"github.com/luminyra/lark/internal/domain/chat"
)

// RecallReported recalls one of the messages of a report, for an operator,
// whatever its age and its conversation, and leaves the report as it is.
// Only a message that was reported can be recalled so.
type RecallReported struct {
	Operator
	ReportID int64
	Seq      int64
	Reason   string
}

// Validate checks the report, the seq and the reason.
func (c RecallReported) Validate() error {
	if err := checkReport(c.ReportID); err != nil {
		return err
	}
	if c.Seq <= 0 {
		return chat.Invalid("seq", "seq is required")
	}
	return chat.CheckReason(c.Reason)
}

type recallReportedHandler struct{ s *Service }

func (h recallReportedHandler) Handle(ctx context.Context, in RecallReported) (struct{}, error) {
	r, c, err := h.s.reported(ctx, in.Operator, in.ReportID)
	if err != nil {
		return struct{}{}, err
	}
	if c == nil || !slices.Contains(r.Seqs, in.Seq) {
		return struct{}{}, chat.ErrMessageNotFound
	}
	target, err := h.s.o.Store.Message(ctx, c.ID, in.Seq)
	if err != nil {
		return struct{}{}, err
	}
	if target.Recalled {
		return struct{}{}, chat.ErrNotRecallable
	}
	if _, err := h.s.recall(ctx, in.actor(), c, target); err != nil {
		return struct{}{}, err
	}
	r.Recalled++
	if err := h.s.o.Store.UpdateReport(ctx, r); err != nil {
		return struct{}{}, err
	}
	return struct{}{}, in.record(ctx, h.s, audit.RecallMessage, audit.Report, r.ID, in.Reason,
		map[string]any{"conversation": strconv.FormatInt(c.ID, 10), "seq": in.Seq})
}

// RecallReported runs the RecallReported command.
func (s *Service) RecallReported(ctx context.Context, op Operator, report, seq int64, reason string) error {
	_, err := s.cmd.recallReported.Handle(ctx, RecallReported{op, report, seq, reason})
	return err
}

// reported locks a report and, before it, its conversation, which is nil once
// it is gone. ReportMessages takes them in the same order.
func (s *Service) reported(ctx context.Context, op Operator, id int64) (chat.Report, *chat.Conversation, error) {
	r, err := s.o.Store.Report(ctx, op.App, id)
	if err != nil {
		return chat.Report{}, nil, err
	}
	var conversation *chat.Conversation
	c, err := s.o.Store.LockConversation(ctx, op.App, r.ConversationID)
	switch {
	case err == nil:
		conversation = &c
	case !errors.Is(err, chat.ErrNotFound):
		return chat.Report{}, nil, err
	}
	r, err = s.o.Store.LockReport(ctx, op.App, id)
	return r, conversation, err
}
