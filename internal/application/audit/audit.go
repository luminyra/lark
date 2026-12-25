// Package audit names what lark records of what operators do in the console:
// in which app, what they did, to what and why. The records are
// github.com/luminyra/wake events in a stream per app; a command that records
// with the context of its transaction commits the change and its record
// together. No record says what a message says.
package audit

import (
	"context"
	"errors"

	"github.com/luminyra/wake"
)

// The actions.
const (
	SilenceGroup    = "group.silence"
	UnsilenceGroup  = "group.unsilence"
	DisbandGroup    = "group.disband"
	SilenceMember   = "member.silence"
	UnsilenceMember = "member.unsilence"
	RemoveMember    = "member.remove"
	RecallMessage   = "message.recall"
	OpenReport      = "report.open"
	SettleReport    = "report.settle"
)

// The types of resources. What is done to a member of a group is recorded of
// the group, with the member in the attribute user.
const (
	Group  = "group"
	Report = "report"
)

// Recorder records events; *wake.Recorder is one.
type Recorder interface {
	Record(ctx context.Context, e wake.Event) (wake.Event, error)
}

// Entry is what an operator did.
type Entry struct {
	App string
	// Operator is their ward user ID.
	Operator string
	Action   string
	// Resource is one of the types above, and ID names it.
	Resource, ID string
	Reason       string
	Attrs        map[string]any
}

var errNoRecorder = errors.New("audit: no recorder")

// Record records e. Without a recorder it fails, and with it the command:
// operators do nothing that is not recorded.
func Record(ctx context.Context, r Recorder, e Entry) error {
	if r == nil {
		return errNoRecorder
	}
	_, err := r.Record(ctx, wake.Event{
		Stream: e.App, Actor: wake.UserActor(e.Operator), Action: e.Action,
		Resource: wake.Resource{Type: e.Resource, ID: e.ID}, Outcome: wake.Success, Reason: e.Reason, Attrs: e.Attrs,
	})
	return err
}
