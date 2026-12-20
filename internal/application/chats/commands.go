package chats

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/errs"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/writ"
)

// Every use case that writes is a writ command in a file of its own
// (send_message.go, create_group.go, ...): an input that embeds the Caller
// or the Admin and validates what it can by itself, and a handler. Service
// builds each command once, in New, with these layers, outermost first:
//
//	Options.Layers   trace and log each call (otelwrit, writ.Log)
//	refusals         domain errors are the caller's doing, not failures
//	limit            the send or append rate of the caller, where it applies
//	writ.Validate    the input's Validate, before any I/O
//	before           the handler's checks that need the options, such as the
//	                 word filter, once and outside the transaction
//	settled          an outcome that commits and still fails, such as a
//	                 stream found ended
//	Options.Commit   the transaction, and the outbox of lark's events
//
// The handler runs in the transaction of its context: every read and
// write of the Store joins it. It raises the domain events of lark's
// events with writ.Raise, which Commit stages in the events outbox in the
// same transaction, and stages deliveries to devices through Events. A
// transaction that fails to serialize runs the handler again, so a
// handler reads what it changes inside the call. Reads are not commands:
// they need neither a transaction nor events, and the transports already
// trace each request.
type commands struct {
	createDirect      writ.Command[CreateDirect, chat.View]
	createGroup       writ.Command[CreateGroup, chat.View]
	updateGroup       writ.Command[UpdateGroup, chat.View]
	disband           writ.Command[Disband, struct{}]
	hide              writ.Command[Hide, struct{}]
	setMuted          writ.Command[SetMuted, struct{}]
	setPinned         writ.Command[SetPinned, time.Time]
	addMembers        writ.Command[AddMembers, []string]
	adminAddMembers   writ.Command[AdminAddMembers, []string]
	removeMember      writ.Command[RemoveMember, struct{}]
	leave             writ.Command[Leave, struct{}]
	setRole           writ.Command[SetRole, struct{}]
	transfer          writ.Command[Transfer, struct{}]
	setMemberSilence  writ.Command[SetMemberSilence, struct{}]
	setGroupSilence   writ.Command[SetGroupSilence, chat.View]
	send              writ.Command[SendMessage, Sent]
	markRead          writ.Command[MarkRead, ReadPosition]
	recall            writ.Command[Recall, chat.Message]
	edit              writ.Command[Edit, chat.Message]
	clearHistory      writ.Command[ClearHistory, Cleared]
	setAttributes     writ.Command[SetAttributes, AttributesSet]
	setDirectAccess   writ.Command[SetDirectAccess, AccessDecided]
	startStream       writ.Command[StartStream, Started]
	appendStream      writ.Command[AppendStream, Appended]
	finishStream      writ.Command[FinishStream, Finished]
	abortStream       writ.Command[AbortStream, chat.Stream]
	expireStream      writ.Command[ExpireStream, bool]
	removeDeletedUser writ.Command[RemoveDeletedUser, struct{}]
	recordUser        writ.Command[RecordUser, struct{}]
}

// build builds the commands of s.
func (s *Service) build() {
	chain := func(extra ...writ.Layer) []writ.Layer {
		l := append(slices.Clone(s.o.Layers), refusals())
		l = append(l, extra...)
		return append(l, s.o.Commit)
	}
	valid := writ.Validate()
	sends, appends := limit(s.o.SendLimit), limit(s.o.AppendLimit)

	createGroup, updateGroup := createGroupHandler{s}, updateGroupHandler{s}
	addMembers, adminAddMembers := addMembersHandler{s}, adminAddMembersHandler{s}
	silence := setMemberSilenceHandler{s}
	send, edit, recall := sendHandler{s}, editHandler{s}, recallHandler{s}
	setAttributes, startStream := setAttributesHandler{s}, startStreamHandler{s}
	s.cmd = commands{
		createDirect:      writ.NewCommand("chats.CreateDirect", createDirectHandler{s}, chain(valid)...),
		createGroup:       writ.NewCommand("chats.CreateGroup", createGroup, chain(valid, before[CreateGroup, chat.View](createGroup.prepare))...),
		updateGroup:       writ.NewCommand("chats.UpdateGroup", updateGroup, chain(valid, before[UpdateGroup, chat.View](updateGroup.prepare))...),
		disband:           writ.NewCommand("chats.Disband", disbandHandler{s}, chain(valid)...),
		hide:              writ.NewCommand("chats.Hide", hideHandler{s}, chain(valid)...),
		setMuted:          writ.NewCommand("chats.SetMuted", setMutedHandler{s}, chain(valid)...),
		setPinned:         writ.NewCommand("chats.SetPinned", setPinnedHandler{s}, chain(valid)...),
		addMembers:        writ.NewCommand("chats.AddMembers", addMembers, chain(valid, before[AddMembers, []string](addMembers.prepare))...),
		adminAddMembers:   writ.NewCommand("chats.AdminAddMembers", adminAddMembers, chain(valid, before[AdminAddMembers, []string](adminAddMembers.prepare))...),
		removeMember:      writ.NewCommand("chats.RemoveMember", removeMemberHandler{s}, chain(valid)...),
		leave:             writ.NewCommand("chats.Leave", leaveHandler{s}, chain(valid)...),
		setRole:           writ.NewCommand("chats.SetRole", setRoleHandler{s}, chain(valid)...),
		transfer:          writ.NewCommand("chats.Transfer", transferHandler{s}, chain(valid)...),
		setMemberSilence:  writ.NewCommand("chats.SetMemberSilence", silence, chain(valid, before[SetMemberSilence, struct{}](silence.prepare))...),
		setGroupSilence:   writ.NewCommand("chats.SetGroupSilence", setGroupSilenceHandler{s}, chain(valid)...),
		send:              writ.NewCommand("chats.Send", send, chain(sends, valid, before[SendMessage, Sent](send.prepare))...),
		markRead:          writ.NewCommand("chats.MarkRead", markReadHandler{s}, chain(valid)...),
		recall:            writ.NewCommand("chats.Recall", recall, chain(valid, sends)...),
		edit:              writ.NewCommand("chats.Edit", edit, chain(valid, sends, before[Edit, chat.Message](edit.prepare))...),
		clearHistory:      writ.NewCommand("chats.ClearHistory", clearHistoryHandler{s}, chain(valid)...),
		setAttributes:     writ.NewCommand("chats.SetAttributes", setAttributes, chain(valid, before[SetAttributes, AttributesSet](setAttributes.prepare))...),
		setDirectAccess:   writ.NewCommand("chats.SetDirectAccess", setDirectAccessHandler{s}, chain(valid)...),
		startStream:       writ.NewCommand("chats.StartStream", startStream, chain(valid, before[StartStream, Started](startStream.prepare), sends)...),
		appendStream:      writ.NewCommand("chats.AppendStream", appendStreamHandler{s}, chain(valid, appends, settled[AppendStream, Appended]())...),
		finishStream:      writ.NewCommand("chats.FinishStream", finishStreamHandler{s}, chain(valid, settled[FinishStream, Finished]())...),
		abortStream:       writ.NewCommand("chats.AbortStream", abortStreamHandler{s}, chain(valid)...),
		expireStream:      writ.NewCommand("chats.ExpireStream", expireStreamHandler{s}, chain()...),
		removeDeletedUser: writ.NewCommand("chats.RemoveDeletedUser", removeDeletedUserHandler{s}, chain()...),
		recordUser:        writ.NewCommand("chats.RecordUser", recordUserHandler{s}, chain()...),
	}
}

// limitKey is the key of the caller's send and append rates.
func (c Caller) limitKey() string { return c.App + ":" + c.User }

// limit refuses the calls of an input with a Caller beyond l's rate, with
// chat.ErrRateLimited; a nil l adds no layer.
func limit(l Limiter) writ.Middleware {
	if l == nil {
		return nil
	}
	return func(ctx context.Context, call writ.Call, next func(context.Context) error) error {
		if in, ok := call.Input.(interface{ limitKey() string }); ok && !l.Allow(ctx, in.limitKey()) {
			return chat.ErrRateLimited
		}
		return next(ctx)
	}
}

// before runs prepare on each input before the rest of the chain, which
// gets the input it returns: the checks of a handler that need the
// service's options, and the normalizing of the input, such as the word
// filter's masking, done once and outside the transaction.
func before[In, Out any](prepare func(In) (In, error)) writ.Decorator[In, Out] {
	return func(_ writ.Info, next writ.Handler[In, Out]) writ.Handler[In, Out] {
		return writ.Func[In, Out](func(ctx context.Context, in In) (Out, error) {
			in, err := prepare(in)
			if err != nil {
				var zero Out
				return zero, err
			}
			return next.Handle(ctx, in)
		})
	}
}

// outcome is the result of a command that may commit what it recorded and
// still fail, such as an append that finds its stream idle and ends it.
type outcome interface{ failure() error }

// settled returns the failure of a committed outcome as the command's
// error. It goes outside the transaction, which then commits.
func settled[In any, Out outcome]() writ.Decorator[In, Out] {
	return func(_ writ.Info, next writ.Handler[In, Out]) writ.Handler[In, Out] {
		return writ.Func[In, Out](func(ctx context.Context, in In) (Out, error) {
			out, err := next.Handle(ctx, in)
			if err == nil {
				err = out.failure()
			}
			if err != nil {
				var zero Out
				return zero, err
			}
			return out, nil
		})
	}
}

// refusals gives the errors of the domain, those with a LARK_ code, the
// HTTP status that writ.Log and otelwrit read, so that they are logged as
// the caller's doing rather than as failures. The errors still match what
// they matched, carry the same codes and read the same.
func refusals() writ.Middleware {
	return func(ctx context.Context, _ writ.Call, next func(context.Context) error) error {
		err := next(ctx)
		if err == nil {
			return nil
		}
		if code, ok := errs.Code.Outer(err); ok && strings.HasPrefix(code, "LARK_") {
			return refusal{err, status(err)}
		}
		return err
	}
}

// refusal is a domain error with an HTTP status.
type refusal struct {
	err    error
	status int
}

func (r refusal) Error() string   { return r.err.Error() }
func (r refusal) Unwrap() error   { return r.err }
func (r refusal) HTTPStatus() int { return r.status }

// status is the HTTP status of a domain error, as lark's API answers it.
func status(err error) int {
	switch {
	case errors.Is(err, chat.ErrNotFound), errors.Is(err, chat.ErrMessageNotFound), errors.Is(err, chat.ErrStreamNotFound):
		return 404
	case errors.Is(err, chat.ErrNotMember), errors.Is(err, chat.ErrForbidden), errors.Is(err, chat.ErrContactDenied),
		errors.Is(err, chat.ErrMemberSilenced), errors.Is(err, chat.ErrGroupSilenced):
		return 403
	case errors.Is(err, chat.ErrAccessConflict), errors.Is(err, chat.ErrStreamOutOfOrder):
		return 409
	case errors.Is(err, chat.ErrRateLimited), errors.Is(err, chat.ErrTooManyStreams):
		return 429
	case errors.Is(err, chat.ErrInvalid), errors.Is(err, chat.ErrTooLarge), errors.Is(err, chat.ErrRejected),
		errors.Is(err, chat.ErrInvalidCursor), errors.Is(err, chat.ErrUploadRefused):
		return 400
	}
	return 412 // a failed precondition: not a group, too late, full, ended
}
