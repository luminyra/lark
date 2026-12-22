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
	"slices"
	"strconv"
	"time"

	"github.com/luminyra/dove"
	"github.com/luminyra/errs"
	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/lark/internal/adapter/meter"
	"github.com/luminyra/lark/internal/adapter/wire"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/lark/internal/port/rpc"
	pier "github.com/luminyra/pier/api"
	"github.com/luminyra/seal/pass"
	ward "github.com/luminyra/ward/sdk"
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
// *ward.Verifier does.
type IdentityReader interface {
	ReadIdentity(c pass.Carrier) (ward.Identity, error)
}

// Handler answers forwarded requests.
type Handler struct {
	Chats *chats.Service
	// Apps are the app IDs lark serves.
	Apps []string
	// Gateway, when set, checks the signature of pier's identity headers.
	// Nil takes them unsigned.
	Gateway IdentityReader
	Metrics *meter.Metrics
}

// Caller returns the caller that pier named in a request's headers.
func (h *Handler) Caller(req dove.Message) (chats.Caller, error) {
	var id ward.Identity
	if h.Gateway != nil {
		var err error
		if id, err = h.Gateway.ReadIdentity(pass.MapCarrier(req.Headers)); err != nil {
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
	if !slices.Contains(h.Apps, id.AppID) {
		return chats.Caller{}, ErrUnknownApp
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
	case chatv1.Command_COMMAND_CREATE_DIRECT_CONVERSATION:
		out, err = handle(ctx, req, caller, h.createDirect)
	case chatv1.Command_COMMAND_CREATE_GROUP:
		out, err = handle(ctx, req, caller, h.createGroup)
	case chatv1.Command_COMMAND_GET_CONVERSATION:
		out, err = handle(ctx, req, caller, h.getConversation)
	case chatv1.Command_COMMAND_LIST_CONVERSATIONS:
		out, err = handle(ctx, req, caller, h.listConversations)
	case chatv1.Command_COMMAND_UPDATE_GROUP:
		out, err = handle(ctx, req, caller, h.updateGroup)
	case chatv1.Command_COMMAND_DISBAND_GROUP:
		out, err = handle(ctx, req, caller, h.disband)
	case chatv1.Command_COMMAND_HIDE_CONVERSATION:
		out, err = handle(ctx, req, caller, h.hide)
	case chatv1.Command_COMMAND_SET_MUTED:
		out, err = handle(ctx, req, caller, h.setMuted)
	case chatv1.Command_COMMAND_SET_PINNED:
		out, err = handle(ctx, req, caller, h.setPinned)
	case chatv1.Command_COMMAND_LIST_MEMBERS:
		out, err = handle(ctx, req, caller, h.listMembers)
	case chatv1.Command_COMMAND_ADD_MEMBERS:
		out, err = handle(ctx, req, caller, h.addMembers)
	case chatv1.Command_COMMAND_REMOVE_MEMBER:
		out, err = handle(ctx, req, caller, h.removeMember)
	case chatv1.Command_COMMAND_LEAVE_CONVERSATION:
		out, err = handle(ctx, req, caller, h.leave)
	case chatv1.Command_COMMAND_SET_MEMBER_ROLE:
		out, err = handle(ctx, req, caller, h.setRole)
	case chatv1.Command_COMMAND_TRANSFER_OWNERSHIP:
		out, err = handle(ctx, req, caller, h.transfer)
	case chatv1.Command_COMMAND_CREATE_UPLOAD:
		out, err = handle(ctx, req, caller, h.createUpload)
	case chatv1.Command_COMMAND_GET_DOWNLOAD_URL:
		out, err = handle(ctx, req, caller, h.downloadURL)
	case chatv1.Command_COMMAND_SET_MEMBER_SILENCE:
		out, err = handle(ctx, req, caller, h.setMemberSilence)
	case chatv1.Command_COMMAND_SET_GROUP_SILENCE:
		out, err = handle(ctx, req, caller, h.setGroupSilence)
	case chatv1.Command_COMMAND_CLEAR_HISTORY:
		out, err = handle(ctx, req, caller, h.clearHistory)
	case chatv1.Command_COMMAND_START_STREAM:
		out, err = handle(ctx, req, caller, h.startStream)
	case chatv1.Command_COMMAND_APPEND_STREAM:
		out, err = handle(ctx, req, caller, h.appendStream)
	case chatv1.Command_COMMAND_FINISH_STREAM:
		out, err = handle(ctx, req, caller, h.finishStream)
	case chatv1.Command_COMMAND_ABORT_STREAM:
		out, err = handle(ctx, req, caller, h.abortStream)
	case chatv1.Command_COMMAND_LIST_STREAMS:
		out, err = handle(ctx, req, caller, h.listStreams)
	case chatv1.Command_COMMAND_GET_STREAM:
		out, err = handle(ctx, req, caller, h.getStream)
	case chatv1.Command_COMMAND_SEARCH_MESSAGES:
		out, err = handle(ctx, req, caller, h.search)
	case chatv1.Command_COMMAND_ADD_REACTION:
		out, err = handle(ctx, req, caller, h.addReaction)
	case chatv1.Command_COMMAND_REMOVE_REACTION:
		out, err = handle(ctx, req, caller, h.removeReaction)
	case chatv1.Command_COMMAND_LIST_REACTIONS:
		out, err = handle(ctx, req, caller, h.listReactions)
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

func (h *Handler) clearHistory(ctx context.Context, caller chats.Caller, r *chatv1.ClearHistoryRequest) (*chatv1.ClearHistoryResponse, error) {
	cleared, err := h.Chats.ClearHistory(ctx, caller, r.GetConversationId(), r.GetThroughSeq())
	if err != nil {
		return nil, err
	}
	return wire.Cleared(cleared), nil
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

func (h *Handler) search(ctx context.Context, caller chats.Caller, r *chatv1.SearchMessagesRequest) (*chatv1.SearchMessagesResponse, error) {
	in, err := wire.SearchInput(r)
	if err != nil {
		return nil, err
	}
	start := time.Now()
	found, next, err := h.Chats.Search(ctx, caller, in)
	h.Metrics.Search(ctx, "socket", time.Since(start), err)
	if err != nil {
		return nil, err
	}
	return wire.Found(found, next), nil
}

func (h *Handler) recall(ctx context.Context, caller chats.Caller, r *chatv1.RecallMessageRequest) (*chatv1.RecallMessageResponse, error) {
	m, err := h.Chats.Recall(ctx, caller, r.GetConversationId(), r.GetSeq())
	if err != nil {
		return nil, err
	}
	return &chatv1.RecallMessageResponse{Event: wire.Message(m)}, nil
}

func (h *Handler) edit(ctx context.Context, caller chats.Caller, r *chatv1.EditMessageRequest) (*chatv1.EditMessageResponse, error) {
	m, err := h.Chats.Edit(ctx, caller, r.GetConversationId(), r.GetSeq(), wire.Edit(r))
	if err != nil {
		return nil, err
	}
	return &chatv1.EditMessageResponse{Event: wire.Message(m)}, nil
}

func (h *Handler) addReaction(ctx context.Context, caller chats.Caller, r *chatv1.AddReactionRequest) (*chatv1.AddReactionResponse, error) {
	res, err := h.Chats.AddReaction(ctx, caller, r.GetConversationId(), r.GetSeq(), r.GetEmoji())
	if err != nil {
		return nil, err
	}
	event, counts := wire.Reacted(res)
	return &chatv1.AddReactionResponse{Event: event, Reactions: counts}, nil
}

func (h *Handler) removeReaction(ctx context.Context, caller chats.Caller, r *chatv1.RemoveReactionRequest) (*chatv1.RemoveReactionResponse, error) {
	res, err := h.Chats.RemoveReaction(ctx, caller, r.GetConversationId(), r.GetSeq(), r.GetEmoji())
	if err != nil {
		return nil, err
	}
	event, counts := wire.Reacted(res)
	return &chatv1.RemoveReactionResponse{Event: event, Reactions: counts}, nil
}

func (h *Handler) listReactions(ctx context.Context, caller chats.Caller, r *chatv1.ListReactionsRequest) (*chatv1.ListReactionsResponse, error) {
	list, next, err := h.Chats.ListReactions(ctx, caller, r.GetConversationId(), r.GetSeq(), r.GetEmoji(), int(r.GetPageSize()), r.GetPageToken())
	if err != nil {
		return nil, err
	}
	return wire.Reactions(list, next), nil
}

func (h *Handler) createDirect(ctx context.Context, caller chats.Caller, r *chatv1.CreateDirectConversationRequest) (*chatv1.Conversation, error) {
	v, err := h.Chats.CreateDirect(ctx, caller, r.GetPeerId())
	if err != nil {
		return nil, err
	}
	return wire.Conversation(v), nil
}

func (h *Handler) createGroup(ctx context.Context, caller chats.Caller, r *chatv1.CreateGroupRequest) (*chatv1.Conversation, error) {
	v, err := h.Chats.CreateGroup(ctx, caller, chats.GroupInput{Name: r.GetName(), AvatarKey: r.GetAvatarKey(), MemberIDs: r.GetMemberIds()})
	if err != nil {
		return nil, err
	}
	return wire.Conversation(v), nil
}

func (h *Handler) getConversation(ctx context.Context, caller chats.Caller, r *chatv1.GetConversationRequest) (*chatv1.Conversation, error) {
	v, err := h.Chats.GetView(ctx, caller, r.GetConversationId(), r.GetIncludeSummary())
	if err != nil {
		return nil, err
	}
	return wire.Conversation(v), nil
}

func (h *Handler) listConversations(ctx context.Context, caller chats.Caller, r *chatv1.ListConversationsRequest) (*chatv1.ListConversationsResponse, error) {
	views, next, err := h.Chats.ListViews(ctx, caller, chats.ListQuery{
		Size: int(r.GetPageSize()), Token: r.GetPageToken(), Order: wire.Order(r.GetOrder()), Summary: r.GetIncludeSummary(),
		Filter: wire.Filter(r),
	})
	if err != nil {
		return nil, err
	}
	return &chatv1.ListConversationsResponse{Conversations: wire.Conversations(views), NextPageToken: next}, nil
}

func (h *Handler) updateGroup(ctx context.Context, caller chats.Caller, r *chatv1.UpdateGroupRequest) (*chatv1.Conversation, error) {
	v, err := h.Chats.UpdateGroup(ctx, caller, r.GetConversationId(), r.Name, r.AvatarKey)
	if err != nil {
		return nil, err
	}
	return wire.Conversation(v), nil
}

func (h *Handler) disband(ctx context.Context, caller chats.Caller, r *chatv1.DisbandGroupRequest) (*chatv1.DisbandGroupResponse, error) {
	return &chatv1.DisbandGroupResponse{}, h.Chats.Disband(ctx, caller, r.GetConversationId())
}

func (h *Handler) hide(ctx context.Context, caller chats.Caller, r *chatv1.HideConversationRequest) (*chatv1.HideConversationResponse, error) {
	return &chatv1.HideConversationResponse{}, h.Chats.Hide(ctx, caller, r.GetConversationId())
}

func (h *Handler) setMuted(ctx context.Context, caller chats.Caller, r *chatv1.SetMutedRequest) (*chatv1.SetMutedResponse, error) {
	return &chatv1.SetMutedResponse{}, h.Chats.SetMuted(ctx, caller, r.GetConversationId(), r.GetMuted())
}

func (h *Handler) setPinned(ctx context.Context, caller chats.Caller, r *chatv1.SetPinnedRequest) (*chatv1.SetPinnedResponse, error) {
	at, err := h.Chats.SetPinned(ctx, caller, r.GetConversationId(), r.GetPinned())
	if err != nil {
		return nil, err
	}
	return &chatv1.SetPinnedResponse{PinTime: wire.Timestamp(at)}, nil
}

func (h *Handler) listMembers(ctx context.Context, caller chats.Caller, r *chatv1.ListMembersRequest) (*chatv1.ListMembersResponse, error) {
	members, next, err := h.Chats.ListMembers(ctx, caller, r.GetConversationId(), int(r.GetPageSize()), r.GetPageToken())
	if err != nil {
		return nil, err
	}
	return &chatv1.ListMembersResponse{Members: wire.Members(members), NextPageToken: next}, nil
}

func (h *Handler) addMembers(ctx context.Context, caller chats.Caller, r *chatv1.AddMembersRequest) (*chatv1.AddMembersResponse, error) {
	added, err := h.Chats.AddMembers(ctx, caller, r.GetConversationId(), r.GetUserIds())
	if err != nil {
		return nil, err
	}
	return &chatv1.AddMembersResponse{AddedIds: added}, nil
}

func (h *Handler) removeMember(ctx context.Context, caller chats.Caller, r *chatv1.RemoveMemberRequest) (*chatv1.RemoveMemberResponse, error) {
	return &chatv1.RemoveMemberResponse{}, h.Chats.RemoveMember(ctx, caller, r.GetConversationId(), r.GetUserId())
}

func (h *Handler) leave(ctx context.Context, caller chats.Caller, r *chatv1.LeaveConversationRequest) (*chatv1.LeaveConversationResponse, error) {
	return &chatv1.LeaveConversationResponse{}, h.Chats.Leave(ctx, caller, r.GetConversationId())
}

func (h *Handler) setRole(ctx context.Context, caller chats.Caller, r *chatv1.SetMemberRoleRequest) (*chatv1.SetMemberRoleResponse, error) {
	return &chatv1.SetMemberRoleResponse{}, h.Chats.SetRole(ctx, caller, r.GetConversationId(), r.GetUserId(), chat.Enum[chat.Role](r.GetRole()))
}

func (h *Handler) transfer(ctx context.Context, caller chats.Caller, r *chatv1.TransferOwnershipRequest) (*chatv1.TransferOwnershipResponse, error) {
	return &chatv1.TransferOwnershipResponse{}, h.Chats.Transfer(ctx, caller, r.GetConversationId(), r.GetUserId())
}

func (h *Handler) createUpload(ctx context.Context, caller chats.Caller, r *chatv1.CreateUploadRequest) (*chatv1.CreateUploadResponse, error) {
	u, err := h.Chats.CreateUpload(ctx, caller, wire.UploadInput(r))
	if err != nil {
		return nil, err
	}
	return wire.Upload(u), nil
}

func (h *Handler) downloadURL(ctx context.Context, caller chats.Caller, r *chatv1.GetDownloadURLRequest) (*chatv1.GetDownloadURLResponse, error) {
	url, expires, err := h.Chats.DownloadURL(ctx, caller, r.GetConversationId(), r.GetKey())
	if err != nil {
		return nil, err
	}
	return &chatv1.GetDownloadURLResponse{Url: url, ExpireTime: wire.Timestamp(expires)}, nil
}

func (h *Handler) setMemberSilence(ctx context.Context, caller chats.Caller, r *chatv1.SetMemberSilenceRequest) (*chatv1.SetMemberSilenceResponse, error) {
	until, err := wire.SilenceUntil(r)
	if err != nil {
		return nil, err
	}
	return &chatv1.SetMemberSilenceResponse{}, h.Chats.SetMemberSilence(ctx, caller, r.GetConversationId(), r.GetUserId(), until)
}

func (h *Handler) setGroupSilence(ctx context.Context, caller chats.Caller, r *chatv1.SetGroupSilenceRequest) (*chatv1.Conversation, error) {
	v, err := h.Chats.SetGroupSilence(ctx, caller, r.GetConversationId(), r.GetSilenceAll())
	if err != nil {
		return nil, err
	}
	return wire.Conversation(v), nil
}

func (h *Handler) startStream(ctx context.Context, caller chats.Caller, r *chatv1.StartStreamRequest) (*chatv1.StartStreamResponse, error) {
	st, duplicate, err := h.Chats.StartStream(ctx, caller, wire.StreamInput(r))
	if err != nil {
		return nil, err
	}
	return &chatv1.StartStreamResponse{Stream: wire.Stream(st), Duplicate: duplicate}, nil
}

func (h *Handler) appendStream(ctx context.Context, caller chats.Caller, r *chatv1.AppendStreamRequest) (*chatv1.AppendStreamResponse, error) {
	a, err := h.Chats.AppendStream(ctx, caller, r.GetConversationId(), r.GetStreamId(), int(r.GetIndex()), r.GetText())
	if err != nil {
		return nil, err
	}
	return wire.Appended(a), nil
}

func (h *Handler) finishStream(ctx context.Context, caller chats.Caller, r *chatv1.FinishStreamRequest) (*chatv1.FinishStreamResponse, error) {
	m, duplicate, err := h.Chats.FinishStream(ctx, caller, r.GetConversationId(), r.GetStreamId(), int(r.GetNextIndex()))
	if err != nil {
		return nil, err
	}
	if !duplicate {
		h.Metrics.Sent(ctx, rpc.KindName(m.Kind), "socket")
	}
	return &chatv1.FinishStreamResponse{Message: wire.Message(m), Duplicate: duplicate}, nil
}

func (h *Handler) abortStream(ctx context.Context, caller chats.Caller, r *chatv1.AbortStreamRequest) (*chatv1.Stream, error) {
	st, err := h.Chats.AbortStream(ctx, caller, r.GetConversationId(), r.GetStreamId())
	if err != nil {
		return nil, err
	}
	return wire.Stream(st), nil
}

func (h *Handler) listStreams(ctx context.Context, caller chats.Caller, r *chatv1.ListStreamsRequest) (*chatv1.ListStreamsResponse, error) {
	list, err := h.Chats.Streams(ctx, caller, r.GetConversationId())
	if err != nil {
		return nil, err
	}
	return &chatv1.ListStreamsResponse{Streams: wire.Streams(list)}, nil
}

func (h *Handler) getStream(ctx context.Context, caller chats.Caller, r *chatv1.GetStreamRequest) (*chatv1.Stream, error) {
	st, err := h.Chats.GetStream(ctx, caller, r.GetConversationId(), r.GetStreamId())
	if err != nil {
		return nil, err
	}
	return wire.Stream(st), nil
}
