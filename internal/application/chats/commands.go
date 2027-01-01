package chats

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/errs"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/writ"
)

// Every use case that writes is a writ command in a file of its own
// (send_message.go, create_group.go, ...): an input that embeds the Caller
// the Admin or the Operator and validates what it can by itself, and a handler. Service
// builds each command once, in New, with these layers, outermost first:
//
//	Options.Layers   trace and log each call (otelwrit, and writ.Log,
//	                 which takes Refused for the domain's refusals)
//	writ.Validate    the input's Validate, before any I/O
//	limit            the send or append rate of the caller, where it
//	                 applies: an invalid input costs the caller nothing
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
	adminCreateGroup  writ.Command[AdminCreateGroup, GroupCreated]
	updateGroup       writ.Command[UpdateGroup, chat.View]
	disband           writ.Command[Disband, struct{}]
	hide              writ.Command[Hide, struct{}]
	unhide            writ.Command[Unhide, struct{}]
	setMuted          writ.Command[SetMuted, struct{}]
	setPinned         writ.Command[SetPinned, time.Time]
	markUnread        writ.Command[MarkUnread, struct{}]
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
	addReaction       writ.Command[React, Reacted]
	removeReaction    writ.Command[React, Reacted]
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
	reportMessages    writ.Command[ReportMessages, Reported]

	updateNotificationSettings writ.Command[UpdateNotificationSettings, chat.NotificationSettings]

	// The operators' commands.
	operatorSilenceGroup  writ.Command[OperatorSilenceGroup, struct{}]
	operatorSilenceMember writ.Command[OperatorSilenceMember, chat.Membership]
	operatorRemoveMember  writ.Command[OperatorRemoveMember, struct{}]
	operatorDisband       writ.Command[OperatorDisband, struct{}]
	openReport            writ.Command[OpenReport, OpenedReport]
	recallReported        writ.Command[RecallReported, struct{}]
	settleReport          writ.Command[SettleReport, struct{}]
}

// build builds the commands of s.
func (s *Service) build() {
	chain := func(extra ...writ.Layer) []writ.Layer {
		l := append(slices.Clone(s.o.Layers), extra...)
		return append(l, s.o.Commit)
	}
	valid := writ.Validate()
	sends := s.rateLimit(s.o.SendLimit, func(l UserLimits) Rate { return l.Send })
	reports := s.rateLimit(s.o.ReportLimit, func(l UserLimits) Rate { return l.Report })
	appends := limit(s.o.AppendLimit)

	createGroup, updateGroup := createGroupHandler{s}, updateGroupHandler{s}
	adminCreateGroup := adminCreateGroupHandler{s}
	addMembers, adminAddMembers := addMembersHandler{s}, adminAddMembersHandler{s}
	silence := setMemberSilenceHandler{s}
	send, edit, recall := sendHandler{s}, editHandler{s}, recallHandler{s}
	react := reactHandler{s}
	report, settle, silenceMember := reportMessagesHandler{s}, settleReportHandler{s}, operatorSilenceMemberHandler{s}
	setAttributes, startStream := setAttributesHandler{s}, startStreamHandler{s}
	s.cmd = commands{
		createDirect:      writ.NewCommand("chats.CreateDirect", createDirectHandler{s}, chain(valid)...),
		createGroup:       writ.NewCommand("chats.CreateGroup", createGroup, chain(valid, before[CreateGroup, chat.View](createGroup.prepare), stores[CreateGroup, chat.View](s, createGroup.uploads))...),
		adminCreateGroup:  writ.NewCommand("chats.AdminCreateGroup", adminCreateGroup, chain(valid, before[AdminCreateGroup, GroupCreated](adminCreateGroup.prepare), stores[AdminCreateGroup, GroupCreated](s, adminCreateGroup.uploads))...),
		updateGroup:       writ.NewCommand("chats.UpdateGroup", updateGroup, chain(valid, before[UpdateGroup, chat.View](updateGroup.prepare), stores[UpdateGroup, chat.View](s, updateGroup.uploads))...),
		disband:           writ.NewCommand("chats.Disband", disbandHandler{s}, chain(valid)...),
		hide:              writ.NewCommand("chats.Hide", hideHandler{s}, chain(valid)...),
		unhide:            writ.NewCommand("chats.Unhide", unhideHandler{s}, chain(valid)...),
		setMuted:          writ.NewCommand("chats.SetMuted", setMutedHandler{s}, chain(valid)...),
		setPinned:         writ.NewCommand("chats.SetPinned", setPinnedHandler{s}, chain(valid)...),
		markUnread:        writ.NewCommand("chats.MarkUnread", markUnreadHandler{s}, chain(valid)...),
		addMembers:        writ.NewCommand("chats.AddMembers", addMembers, chain(valid, before[AddMembers, []string](addMembers.prepare))...),
		adminAddMembers:   writ.NewCommand("chats.AdminAddMembers", adminAddMembers, chain(valid, before[AdminAddMembers, []string](adminAddMembers.prepare))...),
		removeMember:      writ.NewCommand("chats.RemoveMember", removeMemberHandler{s}, chain(valid)...),
		leave:             writ.NewCommand("chats.Leave", leaveHandler{s}, chain(valid)...),
		setRole:           writ.NewCommand("chats.SetRole", setRoleHandler{s}, chain(valid)...),
		transfer:          writ.NewCommand("chats.Transfer", transferHandler{s}, chain(valid)...),
		setMemberSilence:  writ.NewCommand("chats.SetMemberSilence", silence, chain(valid, before[SetMemberSilence, struct{}](silence.prepare))...),
		setGroupSilence:   writ.NewCommand("chats.SetGroupSilence", setGroupSilenceHandler{s}, chain(valid)...),
		send:              writ.NewCommand("chats.Send", send, chain(valid, sends, before[SendMessage, Sent](send.prepare), stores[SendMessage, Sent](s, send.uploads))...),
		markRead:          writ.NewCommand("chats.MarkRead", markReadHandler{s}, chain(valid)...),
		recall:            writ.NewCommand("chats.Recall", recall, chain(valid, sends)...),
		edit:              writ.NewCommand("chats.Edit", edit, chain(valid, sends, before[Edit, chat.Message](edit.prepare))...),
		addReaction:       writ.NewCommand("chats.AddReaction", react, chain(valid, sends, before[React, Reacted](react.prepare))...),
		removeReaction:    writ.NewCommand("chats.RemoveReaction", react, chain(valid, sends, before[React, Reacted](react.prepare))...),
		clearHistory:      writ.NewCommand("chats.ClearHistory", clearHistoryHandler{s}, chain(valid)...),
		setAttributes:     writ.NewCommand("chats.SetAttributes", setAttributes, chain(valid, before[SetAttributes, AttributesSet](setAttributes.prepare))...),
		setDirectAccess:   writ.NewCommand("chats.SetDirectAccess", setDirectAccessHandler{s}, chain(valid)...),
		startStream:       writ.NewCommand("chats.StartStream", startStream, chain(valid, sends, before[StartStream, Started](startStream.prepare))...),
		appendStream:      writ.NewCommand("chats.AppendStream", appendStreamHandler{s}, chain(valid, appends, settled[AppendStream, Appended]())...),
		finishStream:      writ.NewCommand("chats.FinishStream", finishStreamHandler{s}, chain(valid, settled[FinishStream, Finished]())...),
		abortStream:       writ.NewCommand("chats.AbortStream", abortStreamHandler{s}, chain(valid)...),
		expireStream:      writ.NewCommand("chats.ExpireStream", expireStreamHandler{s}, chain()...),
		removeDeletedUser: writ.NewCommand("chats.RemoveDeletedUser", removeDeletedUserHandler{s}, chain()...),
		recordUser:        writ.NewCommand("chats.RecordUser", recordUserHandler{s}, chain()...),

		updateNotificationSettings: writ.NewCommand("chats.UpdateNotificationSettings", updateNotificationSettingsHandler{s}, chain(valid)...),

		// The limit comes last, so that a report that is refused as it stands
		// costs the caller nothing.
		reportMessages: writ.NewCommand("chats.ReportMessages", report, chain(valid, before[ReportMessages, Reported](report.prepare), reports)...),

		operatorSilenceGroup:  writ.NewCommand("chats.OperatorSilenceGroup", operatorSilenceGroupHandler{s}, chain(valid)...),
		operatorSilenceMember: writ.NewCommand("chats.OperatorSilenceMember", silenceMember, chain(valid, before[OperatorSilenceMember, chat.Membership](silenceMember.prepare))...),
		operatorRemoveMember:  writ.NewCommand("chats.OperatorRemoveMember", operatorRemoveMemberHandler{s}, chain(valid)...),
		operatorDisband:       writ.NewCommand("chats.OperatorDisband", operatorDisbandHandler{s}, chain(valid)...),
		openReport:            writ.NewCommand("chats.OpenReport", openReportHandler{s}, chain(valid)...),
		recallReported:        writ.NewCommand("chats.RecallReported", recallReportedHandler{s}, chain(valid)...),
		settleReport:          writ.NewCommand("chats.SettleReport", settle, chain(valid, before[SettleReport, struct{}](settle.prepare))...),
	}
}

// limitKey is the key of what the caller does in the limits.
func (c Caller) limitKey() string { return c.App + ":" + c.User }

// limited is the caller, of an input that embeds them.
func (c Caller) limited() Caller { return c }

// rateLimit refuses the calls of an input with a Caller beyond the rate that
// their app has now, with chat.ErrRateLimited; a nil l adds no layer.
func (s *Service) rateLimit(l RateLimiter, rate func(UserLimits) Rate) writ.Middleware {
	if l == nil {
		return nil
	}
	return func(ctx context.Context, call writ.Call, next func(context.Context) error) error {
		if in, ok := call.Input.(interface{ limited() Caller }); ok {
			if c := in.limited(); !s.allow(ctx, l, c, rate(s.UserLimits(c.App))) {
				return chat.ErrRateLimited
			}
		}
		return next(ctx)
	}
}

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

// Refused reports whether err is a refusal of the domain, an error with a
// LARK_ code, which is the caller's doing rather than a failure: the
// classifier of writ.RefusedWhen, for writ.Log.
func Refused(err error) bool {
	code, ok := errs.Code.Outer(err)
	return ok && strings.HasPrefix(code, "LARK_")
}
