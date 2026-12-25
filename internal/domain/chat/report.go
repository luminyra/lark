package chat

import (
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/luminyra/writ"
)

// ReportState is what became of a report.
type ReportState int8

const (
	// ReportOpen waits for an operator.
	ReportOpen ReportState = 1
	// ReportDismissed is one that an operator did nothing about.
	ReportDismissed ReportState = 2
	// ReportUpheld is one whose messages an operator recalled, or whose
	// senders they silenced.
	ReportUpheld ReportState = 3
)

// Report is a member's report of messages of others to the operators of
// lark. It keeps copies of the messages, which are read apart from it, so
// that whoever reads a report sees none of what they say.
type Report struct {
	ID               int64
	App              string
	ConversationID   int64
	ConversationType ConversationType
	// ConversationName is the group's when the report was made.
	ConversationName string
	// ReporterID is empty once ward deleted the user.
	ReporterID string
	// Kind is one of the configured kinds, such as spam.
	Kind string
	// Note is what the reporter added. It may quote the messages, and so is
	// kept and shown with them alone.
	Note string
	// Seqs are the messages, in ascending order.
	Seqs []int64
	// Reported are the senders of the messages, without those whom ward
	// deleted.
	Reported  []ReportedUser
	State     ReportState
	CreatedAt time.Time
	// Recalled counts the messages that operators recalled through the
	// report.
	Recalled int
	// Copied says that the copies were not deleted yet.
	Copied bool
	// SettledAt, SettledBy, the operator, and SettleReason are of a report
	// that is not open.
	SettledAt    time.Time
	SettledBy    string
	SettleReason string
}

// ReportedUser is a sender of reported messages.
type ReportedUser struct {
	UserID string
	// SilencedUntil is until when settling the report silenced them; zero
	// when it did not.
	SilencedUntil time.Time
}

// Against returns the place of user in r.Reported, or -1.
func (r Report) Against(user string) int {
	return slices.IndexFunc(r.Reported, func(u ReportedUser) bool { return u.UserID == user })
}

// Readable reports whether the copies of r's messages may be read at now:
// until keep has passed since it was settled, whether or not they were
// deleted yet.
func (r Report) Readable(keep time.Duration, now time.Time) bool {
	return r.Copied && (r.SettledAt.IsZero() || now.Before(r.SettledAt.Add(keep)))
}

// The limits of reports.
const (
	// MaxReported bounds the messages of a report.
	MaxReported = 20
	// MaxNote bounds, in characters, a reporter's note and an operator's
	// reason.
	MaxNote = 500
	// maxReportKind bounds the name of a kind of report.
	maxReportKind = 64
)

// ValidReportKind reports whether s can name a kind of report: up to 64
// lower case letters, digits, '_' and '-'.
func ValidReportKind(s string) bool {
	return s != "" && len(s) <= maxReportKind && !strings.ContainsFunc(s, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' && r != '-'
	})
}

// CheckNote validates what someone wrote in field, which may be empty.
func CheckNote(field, text string) error {
	if utf8.RuneCountInString(text) > MaxNote || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return Invalid(field, field+" must be at most "+strconv.Itoa(MaxNote)+" characters of text")
	}
	return nil
}

// CheckReason validates why an operator does something, which they must say.
func CheckReason(reason string) error {
	if strings.TrimSpace(reason) == "" {
		return Invalid("reason", "reason must say why")
	}
	return CheckNote("reason", reason)
}

// CanReport reports whether user, who can read m, may report it: a message
// that someone else sent and nobody recalled.
func (m Message) CanReport(user string) error {
	if !m.Kind.Counts() || m.Recalled || m.SenderID == user {
		return ErrNotReportable
	}
	return nil
}

const (
	// EventReported names a ReportChanged of a new report.
	EventReported = "report.created"
	// EventReportSettled names a ReportChanged of a report just settled.
	EventReportSettled = "report.settled"
)

// ReportChanged tells that a report was made or settled. Its aggregate is
// the report. Report has neither the messages nor the note.
type ReportChanged struct {
	writ.EventMeta
	Report Report
}

// Reported returns the ReportChanged of r, just made.
func Reported(r Report) *ReportChanged { return reportChanged(EventReported, r, r.CreatedAt) }

// ReportSettled returns the ReportChanged of r, just settled.
func ReportSettled(r Report) *ReportChanged {
	return reportChanged(EventReportSettled, r, r.SettledAt)
}

func reportChanged(name string, r Report, at time.Time) *ReportChanged {
	r.Note = ""
	return &ReportChanged{
		Name: name, Aggregate: strconv.FormatInt(r.ID, 10), At: at, Report: r,
	}
}
