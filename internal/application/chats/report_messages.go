package chats

import (
	"context"
	"slices"
	"strings"

	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/writ"
)

// ReportMessages reports messages of others in a conversation of the caller,
// which they can read, to the operators. The report copies the messages as
// they are, so that a recall does not take them from the operators. While the
// caller has an open report of the same messages, reporting them again
// returns it.
type ReportMessages struct {
	Caller
	ConversationID int64
	Seqs           []int64
	// Kind is one of ReportRules.Kinds.
	Kind string
	Note string
}

// Reported is a report that ReportMessages made, or had made before.
type Reported struct {
	ID int64
	// Duplicate reports an open report of the same messages.
	Duplicate bool
}

// Validate checks the conversation, the messages, the kind and the note.
func (c ReportMessages) Validate() error {
	if err := checkID(c.ConversationID); err != nil {
		return err
	}
	if len(c.Seqs) == 0 || len(c.Seqs) > chat.MaxReported || slices.Min(c.Seqs) <= 0 {
		return chat.Invalid("seqs", "seqs must name 1 to 20 messages")
	}
	if c.Kind == "" {
		return chat.Invalid("kind", "kind is required")
	}
	return chat.CheckNote("note", c.Note)
}

type reportMessagesHandler struct{ s *Service }

// prepare checks that the app has reports and the kind, and puts the
// messages in order, each once.
func (h reportMessagesHandler) prepare(c ReportMessages) (ReportMessages, error) {
	rules := h.s.app(c.App).Reports
	if !rules.Enabled {
		return c, chat.ErrReportsOff
	}
	if !slices.Contains(rules.Kinds, c.Kind) {
		return c, chat.Invalid("kind", "kind must be one of "+strings.Join(rules.Kinds, ", "))
	}
	c.Seqs, c.Note = slices.Compact(slices.Sorted(slices.Values(c.Seqs))), strings.TrimSpace(c.Note)
	return c, nil
}

// Handle locks the conversation, so that neither a recall nor the deletion of
// the caller comes between reading the messages and keeping them.
func (h reportMessagesHandler) Handle(ctx context.Context, in ReportMessages) (Reported, error) {
	s := h.s
	c, m, err := s.member(ctx, in.Caller, in.ConversationID, true)
	if err != nil {
		return Reported{}, err
	}
	if in.Seqs[0] < m.Floor() {
		return Reported{}, chat.ErrMessageNotFound
	}
	messages, err := s.o.Store.MessagesAt(ctx, c.ID, in.Seqs)
	if err != nil {
		return Reported{}, err
	}
	if len(messages) != len(in.Seqs) {
		return Reported{}, chat.ErrMessageNotFound
	}
	r := chat.Report{
		App: c.App, ConversationID: c.ID, ConversationType: c.Type, ConversationName: c.Name, ReporterID: in.User,
		Kind: in.Kind, Note: in.Note, Seqs: in.Seqs, State: chat.ReportOpen, Copied: true, CreatedAt: s.now(),
	}
	for _, message := range messages {
		if err := message.CanReport(in.User); err != nil {
			return Reported{}, err
		}
		// The messages of an anonymized user have no sender.
		if message.SenderID != "" && r.Against(message.SenderID) < 0 {
			r.Reported = append(r.Reported, chat.ReportedUser{UserID: message.SenderID})
		}
	}
	if r.ID, err = s.o.IDs.Next(); err != nil {
		return Reported{}, err
	}
	id, err := s.o.Store.InsertReport(ctx, r, messages)
	if err != nil {
		return Reported{}, err
	}
	if id != r.ID {
		return Reported{ID: id, Duplicate: true}, nil
	}
	writ.Raise(ctx, chat.Reported(r))
	return Reported{ID: id}, nil
}

// ReportInput is what a caller reports.
type ReportInput struct {
	ConversationID int64
	Seqs           []int64
	Kind, Note     string
}

// ReportMessages runs the ReportMessages command.
func (s *Service) ReportMessages(ctx context.Context, caller Caller, in ReportInput) (Reported, error) {
	return s.cmd.reportMessages.Handle(ctx, ReportMessages{caller, in.ConversationID, in.Seqs, in.Kind, in.Note})
}
