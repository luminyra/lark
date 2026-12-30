package chats

import (
	"context"
	"time"

	"github.com/luminyra/lark/internal/application/audit"
	"github.com/luminyra/lark/internal/domain/chat"
)

// OpenReport reads the messages that a report copied, and its note, for an
// operator. It is a command, since it records who read them: what cannot be
// recorded is not shown.
type OpenReport struct {
	Operator
	ReportID int64
}

// Validate checks the report.
func (c OpenReport) Validate() error { return checkReport(c.ReportID) }

// OpenedReport is what an operator reads of a report.
type OpenedReport struct {
	Note     string
	Messages []OpenedMessage
}

// OpenedMessage is a message as it was when it was reported.
type OpenedMessage struct {
	// Message is the copy. Its Recalled says whether the members see the
	// message no more: it was recalled since, or its group disbanded.
	Message chat.Message
	// AttachmentURL and ThumbnailURL download its attachment and the preview
	// until URLExpires; empty without them, or without Storage.
	AttachmentURL, ThumbnailURL string
	URLExpires                  time.Time
}

type openReportHandler struct{ s *Service }

func (h openReportHandler) Handle(ctx context.Context, in OpenReport) (OpenedReport, error) {
	s := h.s
	r, err := s.o.Store.LockReport(ctx, in.App, in.ReportID)
	if err != nil {
		return OpenedReport{}, err
	}
	if !r.Readable(s.app(in.App).Reports.CopyRetention, s.now()) {
		return OpenedReport{}, chat.ErrReportExpired
	}
	copies, err := s.o.Store.ReportCopies(ctx, r.ID)
	if err != nil {
		return OpenedReport{}, err
	}
	// Of the messages as they are now, only whether they are there matters.
	now, err := s.o.Store.MessagesAt(ctx, r.ConversationID, r.Seqs)
	if err != nil {
		return OpenedReport{}, err
	}
	there := map[int64]bool{}
	for _, m := range now {
		there[m.Seq] = !m.Recalled
	}
	out := OpenedReport{Note: r.Note}
	for _, m := range copies {
		m.Recalled = !there[m.Seq]
		out.Messages = append(out.Messages, OpenedMessage{Message: m})
	}
	return out, in.record(ctx, s, audit.OpenReport, audit.Report, r.ID, "", map[string]any{"messages": len(copies)})
}

// OpenReport runs the OpenReport command, and presigns the downloads of the
// attachments.
func (s *Service) OpenReport(ctx context.Context, op Operator, report int64) (OpenedReport, error) {
	out, err := s.cmd.openReport.Handle(ctx, OpenReport{op, report})
	if err != nil || s.o.Storage == nil {
		return out, err
	}
	for i := range out.Messages {
		m := &out.Messages[i]
		a := m.Message.Content.Attachment
		if a == nil {
			continue
		}
		if m.AttachmentURL, m.URLExpires, err = s.o.Storage.PresignGet(a.Key, a.ContentType); err != nil {
			return OpenedReport{}, err
		}
		if a.ThumbnailKey == "" {
			continue
		}
		if m.ThumbnailURL, _, err = s.o.Storage.PresignGet(a.ThumbnailKey, ""); err != nil {
			return OpenedReport{}, err
		}
	}
	return out, nil
}
