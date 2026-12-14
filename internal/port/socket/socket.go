// Package socket answers the commands that clients send over their pier
// connections, which pier forwards over NATS request and reply.
//
// pier authenticates each connection with ward's access token and names
// the caller in Pier-* headers, which lark trusts as they come: only pier
// and lark may publish on the request subjects, which the NATS accounts or
// permissions of a deployment must ensure.
package socket

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/luminyra/dove"
	"github.com/luminyra/errs"
	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/lark/internal/adapter/meter"
	"github.com/luminyra/lark/internal/adapter/wire"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/port/rpc"
	"google.golang.org/protobuf/proto"
)

// Headers of a forwarded request, as pier sets them.
const (
	HeaderUser     = "Pier-User"
	HeaderSession  = "Pier-Session"
	HeaderDevice   = "Pier-Device"
	HeaderPlatform = "Pier-Platform"
	HeaderApp      = "Pier-App"
	HeaderCommand  = "Pier-Command"
	HeaderMethod   = "Pier-Method"
)

// ServiceID is lark's service in pier, the high 16 bits of its commands.
const ServiceID = 1

// Errors of the socket alone.
var (
	ErrUnknownCommand = errs.Sentinel("LARK_UNKNOWN_COMMAND", errs.Code.Attr("LARK_UNKNOWN_COMMAND"), errs.Public.Attr("lark has no such command."))
	ErrUnknownApp     = errs.Sentinel("LARK_UNKNOWN_APP", errs.Code.Attr("LARK_UNKNOWN_APP"), errs.Public.Attr("The token is for no app that lark serves."))
	ErrBadPayload     = errs.Sentinel("LARK_BAD_PAYLOAD", errs.Code.Attr("LARK_BAD_PAYLOAD"), errs.Public.Attr("The request is not a valid protobuf message of its command."))
)

// Handler answers forwarded requests.
type Handler struct {
	Chats *chats.Service
	// Apps are the app IDs lark serves.
	Apps    []string
	Metrics *meter.Metrics
}

// Caller returns the caller that pier named in a request's headers.
func (h *Handler) Caller(req dove.Message) (chats.Caller, error) {
	c := chats.Caller{
		App: req.Headers[HeaderApp], User: req.Headers[HeaderUser], Session: req.Headers[HeaderSession],
		Device: req.Headers[HeaderDevice], Platform: req.Headers[HeaderPlatform],
	}
	if !slices.Contains(h.Apps, c.App) {
		return chats.Caller{}, ErrUnknownApp
	}
	if c.User == "" {
		return chats.Caller{}, errs.Wrap(ErrBadPayload, "no Pier-User header")
	}
	return c, nil
}

// Reply is the dove.ReplyHandler of lark's request subject.
func (h *Handler) Reply(ctx context.Context, req dove.Message) (dove.Message, error) {
	caller, err := h.Caller(req)
	if err != nil {
		return dove.Message{}, err
	}
	method, err := strconv.Atoi(req.Headers[HeaderMethod])
	if err != nil {
		return dove.Message{}, errs.Wrap(ErrUnknownCommand, "no Pier-Method header")
	}
	var out proto.Message
	switch chatv1.Command(ServiceID<<16 | method) {
	case chatv1.Command_COMMAND_SEND_MESSAGE:
		out, err = handle(ctx, req, caller, h.send)
	case chatv1.Command_COMMAND_MARK_READ:
		out, err = handle(ctx, req, caller, h.markRead)
	case chatv1.Command_COMMAND_TYPING:
		out, err = handle(ctx, req, caller, h.typing)
	case chatv1.Command_COMMAND_SYNC:
		out, err = handle(ctx, req, caller, h.sync)
	case chatv1.Command_COMMAND_PULL_MESSAGES:
		out, err = handle(ctx, req, caller, h.pull)
	case chatv1.Command_COMMAND_RECALL_MESSAGE:
		out, err = handle(ctx, req, caller, h.recall)
	case chatv1.Command_COMMAND_EDIT_MESSAGE:
		out, err = handle(ctx, req, caller, h.edit)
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

func (h *Handler) send(ctx context.Context, caller chats.Caller, r *chatv1.SendMessageRequest) (*chatv1.SendMessageResponse, error) {
	m, duplicate, err := h.Chats.Send(ctx, caller, wire.Draft(r))
	if err != nil {
		return nil, err
	}
	if !duplicate {
		h.Metrics.Sent(ctx, rpc.KindName(m.Kind), "socket")
	}
	return &chatv1.SendMessageResponse{Message: wire.Message(m), Duplicate: duplicate}, nil
}

func (h *Handler) markRead(ctx context.Context, caller chats.Caller, r *chatv1.MarkReadRequest) (*chatv1.MarkReadResponse, error) {
	seq, unread, err := h.Chats.MarkRead(ctx, caller, r.GetConversationId(), r.GetSeq())
	if err != nil {
		return nil, err
	}
	return &chatv1.MarkReadResponse{ReadSeq: seq, UnreadCount: unread}, nil
}

func (h *Handler) typing(ctx context.Context, caller chats.Caller, r *chatv1.TypingRequest) (*chatv1.TypingResponse, error) {
	return &chatv1.TypingResponse{}, h.Chats.Typing(ctx, caller, r.GetConversationId(), r.GetTyping())
}

func (h *Handler) sync(ctx context.Context, caller chats.Caller, r *chatv1.SyncRequest) (*chatv1.SyncResponse, error) {
	start := time.Now()
	res, err := h.Chats.Sync(ctx, caller, r.GetCursor(), int(r.GetLimit()))
	h.Metrics.Sync(ctx, "socket", time.Since(start), err)
	if err != nil {
		return nil, err
	}
	return wire.Sync(res), nil
}

func (h *Handler) pull(ctx context.Context, caller chats.Caller, r *chatv1.PullMessagesRequest) (*chatv1.PullMessagesResponse, error) {
	res, err := h.Chats.Pull(ctx, caller, r.GetConversationId(), r.GetFromSeq(), int(r.GetLimit()), r.GetDirection() == chatv1.Direction_DIRECTION_BACKWARD)
	if err != nil {
		return nil, err
	}
	return wire.Pull(res), nil
}

func (h *Handler) recall(ctx context.Context, caller chats.Caller, r *chatv1.RecallMessageRequest) (*chatv1.RecallMessageResponse, error) {
	m, err := h.Chats.Recall(ctx, caller, r.GetConversationId(), r.GetSeq())
	if err != nil {
		return nil, err
	}
	return &chatv1.RecallMessageResponse{Event: wire.Message(m)}, nil
}

func (h *Handler) edit(ctx context.Context, caller chats.Caller, r *chatv1.EditMessageRequest) (*chatv1.EditMessageResponse, error) {
	m, err := h.Chats.Edit(ctx, caller, r.GetConversationId(), r.GetSeq(), r.GetText())
	if err != nil {
		return nil, err
	}
	return &chatv1.EditMessageResponse{Event: wire.Message(m)}, nil
}
