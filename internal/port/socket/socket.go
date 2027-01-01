// Package socket answers the commands that clients send over their pier
// connections, which pier forwards over NATS request and reply.
//
// pier authenticates each connection with ward's access token and names the
// caller in the Identity-* headers of seal/pass. With gateway secrets, lark
// takes only headers that pier signed with one of them; without, it takes
// them as they come, and the NATS accounts or permissions of a deployment
// must ensure that only pier publishes on the request subjects.
package socket

import (
	"context"
	"errors"
	"strconv"

	"github.com/luminyra/dove"
	"github.com/luminyra/errs"
	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/lark/internal/port/api"
	pier "github.com/luminyra/pier/api"
	"github.com/luminyra/seal/pass"
	ward "github.com/luminyra/ward/sdk/go"
	"github.com/luminyra/ward/sdk/go/apps"
	"google.golang.org/protobuf/proto"
)

// ServiceID is lark's service in pier, the high 16 bits of its commands.
const ServiceID = 1

// Errors of the socket alone.
var (
	ErrUnknownCommand  = errs.Sentinel("LARK_UNKNOWN_COMMAND", errs.Code.Attr("LARK_UNKNOWN_COMMAND"), errs.Public.Attr("lark has no such command."))
	ErrUnknownApp      = errs.Sentinel("LARK_UNKNOWN_APP", errs.Code.Attr("LARK_UNKNOWN_APP"), errs.Public.Attr("The token is for no app that lark serves."))
	ErrBadPayload      = errs.Sentinel("LARK_BAD_PAYLOAD", errs.Code.Attr("LARK_BAD_PAYLOAD"), errs.Public.Attr("The request is not a valid protobuf message of its command."))
	ErrUnauthenticated = errs.Sentinel("LARK_UNAUTHENTICATED", errs.Code.Attr("LARK_UNAUTHENTICATED"), errs.Public.Attr("The request does not say who sent it."))
)

// IdentityReader reads the caller that a gateway signed, as
// *apps.Verifier of ward's SDK does.
type IdentityReader interface {
	ReadIdentity(c pass.Carrier) (ward.Identity, error)
}

// Apps tells which apps lark serves, as *live.Settings does.
type Apps interface {
	// Serve returns nil when lark serves an app now, chat.ErrAppUnusable when
	// it cannot, and chat.ErrAppNotFound when it does not.
	Serve(app string) error
}

// Handler answers forwarded requests.
type Handler struct {
	API *api.API
	// Apps are the apps that lark serves at the moment.
	Apps Apps
	// Gateway, when set, checks the signature of pier's identity headers.
	// Nil takes them unsigned.
	Gateway IdentityReader
}

// Caller returns the caller that pier named in a request's headers.
func (h *Handler) Caller(req dove.Message) (chats.Caller, error) {
	var id ward.Identity
	if h.Gateway != nil {
		var err error
		id, err = h.Gateway.ReadIdentity(pass.MapCarrier(req.Headers))
		if errors.Is(err, apps.ErrNotServed) {
			return chats.Caller{}, ErrUnknownApp
		}
		if err != nil {
			return chats.Caller{}, errs.Wrap(ErrUnauthenticated, err.Error())
		}
	} else {
		p, err := pass.Read(pass.MapCarrier(req.Headers))
		if err != nil {
			return chats.Caller{}, errs.Wrap(ErrUnauthenticated, err.Error())
		}
		id = ward.IdentityFromPass(p)
	}
	if id.UserID == "" {
		return chats.Caller{}, errs.Wrap(ErrUnauthenticated, "no Identity-Subject header")
	}
	switch err := h.Apps.Serve(id.AppID); {
	case errors.Is(err, chat.ErrAppNotFound):
		return chats.Caller{}, ErrUnknownApp
	case err != nil:
		return chats.Caller{}, err
	}
	return chats.Caller{App: id.AppID, User: id.UserID, Session: id.SessionID, Device: id.DeviceID, Platform: id.Platform}, nil
}

// Reply is the dove.ReplyHandler of lark's request subject.
func (h *Handler) Reply(ctx context.Context, req dove.Message) (dove.Message, error) {
	caller, err := h.Caller(req)
	if err != nil {
		return dove.Message{}, err
	}
	r, err := pier.ReadRequest(req.Headers)
	if err != nil {
		return dove.Message{}, errs.Wrap(ErrUnknownCommand, err.Error())
	}
	method := int(r.Method())
	var out proto.Message
	// pier.Command in int32, chatv1.Command's type: ServiceID<<16 is a
	// constant that the compiler checks fits.
	switch chatv1.Command(ServiceID<<16 | int32(r.Method())) {
	case chatv1.Command_COMMAND_SEND_MESSAGE:
		out, err = handle(ctx, req, caller, h.API.SendMessage)
	case chatv1.Command_COMMAND_MARK_READ:
		out, err = handle(ctx, req, caller, h.API.MarkRead)
	case chatv1.Command_COMMAND_TYPING:
		out, err = handle(ctx, req, caller, h.API.Typing)
	case chatv1.Command_COMMAND_SYNC:
		out, err = handle(ctx, req, caller, h.API.Sync)
	case chatv1.Command_COMMAND_PULL_MESSAGES:
		out, err = handle(ctx, req, caller, h.API.PullMessages)
	case chatv1.Command_COMMAND_RECALL_MESSAGE:
		out, err = handle(ctx, req, caller, h.API.RecallMessage)
	case chatv1.Command_COMMAND_EDIT_MESSAGE:
		out, err = handle(ctx, req, caller, h.API.EditMessage)
	case chatv1.Command_COMMAND_CREATE_DIRECT_CONVERSATION:
		out, err = handle(ctx, req, caller, h.API.CreateDirectConversation)
	case chatv1.Command_COMMAND_CREATE_GROUP:
		out, err = handle(ctx, req, caller, h.API.CreateGroup)
	case chatv1.Command_COMMAND_GET_CONVERSATION:
		out, err = handle(ctx, req, caller, h.API.GetConversation)
	case chatv1.Command_COMMAND_LIST_CONVERSATIONS:
		out, err = handle(ctx, req, caller, h.API.ListConversations)
	case chatv1.Command_COMMAND_UPDATE_GROUP:
		out, err = handle(ctx, req, caller, h.API.UpdateGroup)
	case chatv1.Command_COMMAND_DISBAND_GROUP:
		out, err = handle(ctx, req, caller, h.API.DisbandGroup)
	case chatv1.Command_COMMAND_HIDE_CONVERSATION:
		out, err = handle(ctx, req, caller, h.API.HideConversation)
	case chatv1.Command_COMMAND_SET_MUTED:
		out, err = handle(ctx, req, caller, h.API.SetMuted)
	case chatv1.Command_COMMAND_SET_PINNED:
		out, err = handle(ctx, req, caller, h.API.SetPinned)
	case chatv1.Command_COMMAND_LIST_MEMBERS:
		out, err = handle(ctx, req, caller, h.API.ListMembers)
	case chatv1.Command_COMMAND_ADD_MEMBERS:
		out, err = handle(ctx, req, caller, h.API.AddMembers)
	case chatv1.Command_COMMAND_REMOVE_MEMBER:
		out, err = handle(ctx, req, caller, h.API.RemoveMember)
	case chatv1.Command_COMMAND_LEAVE_CONVERSATION:
		out, err = handle(ctx, req, caller, h.API.LeaveConversation)
	case chatv1.Command_COMMAND_SET_MEMBER_ROLE:
		out, err = handle(ctx, req, caller, h.API.SetMemberRole)
	case chatv1.Command_COMMAND_TRANSFER_OWNERSHIP:
		out, err = handle(ctx, req, caller, h.API.TransferOwnership)
	case chatv1.Command_COMMAND_CREATE_UPLOAD:
		out, err = handle(ctx, req, caller, h.API.CreateUpload)
	case chatv1.Command_COMMAND_GET_DOWNLOAD_URL:
		out, err = handle(ctx, req, caller, h.API.GetDownloadURL)
	case chatv1.Command_COMMAND_SET_MEMBER_SILENCE:
		out, err = handle(ctx, req, caller, h.API.SetMemberSilence)
	case chatv1.Command_COMMAND_SET_GROUP_SILENCE:
		out, err = handle(ctx, req, caller, h.API.SetGroupSilence)
	case chatv1.Command_COMMAND_CLEAR_HISTORY:
		out, err = handle(ctx, req, caller, h.API.ClearHistory)
	case chatv1.Command_COMMAND_START_STREAM:
		out, err = handle(ctx, req, caller, h.API.StartStream)
	case chatv1.Command_COMMAND_APPEND_STREAM:
		out, err = handle(ctx, req, caller, h.API.AppendStream)
	case chatv1.Command_COMMAND_FINISH_STREAM:
		out, err = handle(ctx, req, caller, h.API.FinishStream)
	case chatv1.Command_COMMAND_ABORT_STREAM:
		out, err = handle(ctx, req, caller, h.API.AbortStream)
	case chatv1.Command_COMMAND_LIST_STREAMS:
		out, err = handle(ctx, req, caller, h.API.ListStreams)
	case chatv1.Command_COMMAND_GET_STREAM:
		out, err = handle(ctx, req, caller, h.API.GetStream)
	case chatv1.Command_COMMAND_SEARCH_MESSAGES:
		out, err = handle(ctx, req, caller, h.API.SearchMessages)
	case chatv1.Command_COMMAND_ADD_REACTION:
		out, err = handle(ctx, req, caller, h.API.AddReaction)
	case chatv1.Command_COMMAND_REMOVE_REACTION:
		out, err = handle(ctx, req, caller, h.API.RemoveReaction)
	case chatv1.Command_COMMAND_LIST_REACTIONS:
		out, err = handle(ctx, req, caller, h.API.ListReactions)
	case chatv1.Command_COMMAND_MARK_UNREAD:
		out, err = handle(ctx, req, caller, h.API.MarkUnread)
	case chatv1.Command_COMMAND_UNHIDE_CONVERSATION:
		out, err = handle(ctx, req, caller, h.API.UnhideConversation)
	case chatv1.Command_COMMAND_REPORT_MESSAGES:
		out, err = handle(ctx, req, caller, h.API.ReportMessages)
	case chatv1.Command_COMMAND_GET_RULES:
		out, err = handle(ctx, req, caller, h.API.GetRules)
	case chatv1.Command_COMMAND_GET_NOTIFICATION_SETTINGS:
		out, err = handle(ctx, req, caller, h.API.GetNotificationSettings)
	case chatv1.Command_COMMAND_UPDATE_NOTIFICATION_SETTINGS:
		out, err = handle(ctx, req, caller, h.API.UpdateNotificationSettings)
	default:
		return dove.Message{}, errs.Wrap(ErrUnknownCommand, "method "+strconv.Itoa(method))
	}
	if err != nil {
		return dove.Message{}, err
	}
	payload, err := proto.Marshal(out)
	if err != nil {
		return dove.Message{}, err
	}
	return dove.Message{Payload: payload}, nil
}

// handle decodes a request of type In and runs fn.
func handle[In any, PIn interface {
	*In
	proto.Message
}, Out proto.Message](ctx context.Context, req dove.Message, caller chats.Caller, fn func(context.Context, chats.Caller, PIn) (Out, error)) (proto.Message, error) {
	in := PIn(new(In))
	if err := proto.Unmarshal(req.Payload, in); err != nil {
		return nil, errs.Wrap(ErrBadPayload, err.Error())
	}
	return fn(ctx, caller, in)
}
