// Package rpc serves lark.chat.v1.ChatService over gRPC and, through
// trans's gateway, HTTP/JSON, for callers with a ward access token.
package rpc

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/errs"
	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/lark/internal/adapter/meter"
	"github.com/luminyra/lark/internal/adapter/wire"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/seal"
	"github.com/luminyra/seal/pass"
	"github.com/luminyra/trans"
	"github.com/luminyra/trans/rpc/mw"
	ward "github.com/luminyra/ward/sdk"
	"google.golang.org/grpc/metadata"
)

// ErrorDomain qualifies lark's error reasons.
const ErrorDomain trans.Domain = "lark.luminyra.dev"

var (
	errNoApp    = ErrorDomain.Error(trans.PermissionDenied, "LARK_UNKNOWN_APP", "The token is for no app that lark serves.")
	errNotUser  = ErrorDomain.Error(trans.PermissionDenied, "LARK_NOT_A_USER", "An admin key acts for an app, not for a user.")
	errNotAdmin = ErrorDomain.Error(trans.PermissionDenied, "LARK_NOT_ADMIN", "Only an app's admin key may do that.")
)

// Admin keys are seal API keys: AdminKeyPrefix, an ID and a secret, such as
// lark_3fQ9xKp2LmZa_... Each key's record names the app it acts in as its
// tenant and grants AdminScope, which every AdminService method requires.
const (
	AdminKeyPrefix = "lark"
	AdminScope     = "lark.admin"
)

// statuses are the trans codes of lark's error codes.
var statuses = map[string]trans.Code{
	"LARK_CONVERSATION_NOT_FOUND": trans.NotFound,
	"LARK_NOT_MEMBER":             trans.PermissionDenied,
	"LARK_FORBIDDEN":              trans.PermissionDenied,
	"LARK_NOT_A_GROUP":            trans.FailedPrecondition,
	"LARK_MESSAGE_NOT_FOUND":      trans.NotFound,
	"LARK_NOT_RECALLABLE":         trans.FailedPrecondition,
	"LARK_RECALL_EXPIRED":         trans.FailedPrecondition,
	"LARK_NOT_EDITABLE":           trans.FailedPrecondition,
	"LARK_EDIT_EXPIRED":           trans.FailedPrecondition,
	"LARK_GROUP_FULL":             trans.FailedPrecondition,
	"LARK_CONTENT_REJECTED":       trans.InvalidArgument,
	"LARK_RATE_LIMITED":           trans.ResourceExhausted,
	"LARK_TOO_LARGE":              trans.InvalidArgument,
	"LARK_INVALID_ARGUMENT":       trans.InvalidArgument,
	"LARK_INVALID_CURSOR":         trans.InvalidArgument,
	"LARK_CURSOR_EXPIRED":         trans.FailedPrecondition,
	"LARK_UPLOADS_UNAVAILABLE":    trans.FailedPrecondition,
	"LARK_UPLOAD_REFUSED":         trans.InvalidArgument,
	"LARK_CONTACT_DENIED":         trans.PermissionDenied,
	"LARK_ACCESS_CONFLICT":        trans.Aborted,
	"LARK_MEMBER_SILENCED":        trans.PermissionDenied,
	"LARK_GROUP_SILENCED":         trans.PermissionDenied,
	"LARK_STREAM_NOT_FOUND":       trans.NotFound,
	"LARK_STREAM_ENDED":           trans.FailedPrecondition,
	"LARK_STREAM_OUT_OF_ORDER":    trans.Aborted,
	"LARK_TOO_MANY_STREAMS":       trans.ResourceExhausted,
	"LARK_REACTIONS_UNAVAILABLE":  trans.FailedPrecondition,
	"LARK_NOT_REACTABLE":          trans.FailedPrecondition,
	"LARK_TOO_MANY_REACTIONS":     trans.FailedPrecondition,
	"LARK_SEARCH_UNAVAILABLE":     trans.FailedPrecondition,
	"LARK_SEARCH_TOO_BROAD":       trans.DeadlineExceeded,
}

// ToPublic turns lark's domain errors into trans errors, whose reason is
// the error's LARK_ code and whose message is its public one. Other errors
// pass, and trans hides them.
func ToPublic(err error) error {
	code, _ := errs.Code.Outer(err)
	status, ok := statuses[code]
	if !ok {
		return err
	}
	message, _ := errs.Public.Outer(err)
	return errs.Wrap(ErrorDomain.Error(status, code, message), err.Error())
}

// Auth authenticates calls and finds their caller: by the Identity-*
// headers that quay signed, when Gateway is set and a call carries a
// signature, and else by ward's access token.
type Auth struct {
	// Apps are the app IDs lark serves.
	Apps []string
	// Verifier checks access tokens and, with gateway secrets, the
	// signed identity headers.
	Verifier *ward.Verifier
	// Gateway says that Verifier has gateway secrets.
	Gateway bool
	// Admins verifies admin keys; nil accepts none, and AdminService
	// refuses every call.
	Admins *seal.APIKeyVerifier
}

type adminKey struct{}

// isAdminKey reports whether an Authorization value carries an admin key
// rather than an access token.
func isAdminKey(authorization string) bool {
	scheme, token, ok := strings.Cut(authorization, " ")
	return ok && strings.EqualFold(scheme, "Bearer") && strings.HasPrefix(token, AdminKeyPrefix+"_")
}

// IdentityHeaders are the headers that carry a gateway's signed identity,
// which the HTTP gateway passes on to the RPCs.
var IdentityHeaders = []string{
	pass.HeaderIssuer, pass.HeaderSubject, pass.HeaderApp, pass.HeaderSession, pass.HeaderDevice,
	pass.HeaderPlatform, pass.HeaderRoles, pass.HeaderOrg, pass.HeaderOrgRoles, pass.HeaderScopes,
	pass.HeaderAuthMethod, pass.HeaderClientIP, pass.HeaderSignature,
}

// Authenticate fits mw.Authenticate: it verifies the signed identity in the
// call's metadata or its Bearer authorization, and returns a context that
// ward.FromContext reads the caller from.
func (a Auth) Authenticate(ctx context.Context, authorization string) (context.Context, error) {
	if a.Admins != nil && isAdminKey(authorization) {
		_, key, _ := strings.Cut(authorization, " ")
		claims, err := a.Admins.Verify(ctx, key)
		if err != nil {
			return ctx, err
		}
		// No user identity: the ChatService methods refuse the call.
		admin := chats.Admin{App: claims.Tenant, Name: claims.Subject}
		return context.WithValue(seal.WithClaims(ctx, claims), adminKey{}, admin), nil
	}
	md, _ := metadata.FromIncomingContext(ctx)
	if !a.Gateway || len(md.Get(pass.HeaderSignature)) == 0 {
		return a.Verifier.Authenticate(ctx, authorization)
	}
	id, err := a.Verifier.ReadIdentity(metadataCarrier(md))
	if err != nil {
		return ctx, err
	}
	p := id.Pass()
	return pass.WithIdentity(seal.WithClaims(ctx, p.Claims()), p), nil
}

// metadataCarrier adapts gRPC metadata, whose keys are lower case, for
// pass. A key present more than once returns its values joined by line
// feeds, which pass refuses.
type metadataCarrier metadata.MD

func (m metadataCarrier) Get(name string) string {
	return strings.Join(metadata.MD(m).Get(name), "\n")
}

func (m metadataCarrier) Set(name, value string) { metadata.MD(m).Set(name, value) }

func (m metadataCarrier) Del(name string) { metadata.MD(m).Delete(name) }

func (m metadataCarrier) Keys() []string { return slices.Collect(maps.Keys(m)) }

// Caller returns the user who made an authenticated call. A call made
// with an admin key has none.
func (a Auth) Caller(ctx context.Context) (chats.Caller, error) {
	if _, ok := ctx.Value(adminKey{}).(chats.Admin); ok {
		return chats.Caller{}, errNotUser
	}
	id, ok := ward.FromContext(ctx)
	if !ok || !slices.Contains(a.Apps, id.AppID) {
		return chats.Caller{}, errNoApp
	}
	return chats.Caller{App: id.AppID, User: id.UserID, Session: id.SessionID, Device: id.DeviceID, Platform: id.Platform}, nil
}

// Admin returns the app backend that made a call with an admin key.
func (a Auth) Admin(ctx context.Context) (chats.Admin, error) {
	admin, ok := ctx.Value(adminKey{}).(chats.Admin)
	if !ok || !slices.Contains(a.Apps, admin.App) {
		return chats.Admin{}, errNotAdmin
	}
	return admin, nil
}

// Middleware returns the server's middleware: authentication, the request
// log and the error mapping.
func Middleware(auth Auth, logger *slog.Logger) []mw.Server {
	return []mw.Server{
		mw.Authenticate(auth.Authenticate),
		mw.Log(logger, mw.LogConfig{}),
		mw.Authorize(seal.RequireScopes),
		mw.MapErrors(ToPublic),
	}
}

// Server implements ChatService with the use cases.
type Server struct {
	chatv1.UnimplementedChatServiceServer
	Chats   *chats.Service
	Auth    Auth
	Metrics *meter.Metrics
}

var _ chatv1.ChatServiceServer = (*Server)(nil)

func (s *Server) SendMessage(ctx context.Context, r *chatv1.SendMessageRequest) (*chatv1.SendMessageResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	m, duplicate, err := s.Chats.Send(ctx, caller, wire.Draft(r))
	if err != nil {
		return nil, err
	}
	if !duplicate {
		s.Metrics.Sent(ctx, KindName(m.Kind), "http")
	}
	return &chatv1.SendMessageResponse{Message: wire.Message(m), Duplicate: duplicate}, nil
}

// KindName labels a message kind in metrics.
func KindName(k chat.Kind) string {
	switch k {
	case chat.Text:
		return "text"
	case chat.Image:
		return "image"
	case chat.File:
		return "file"
	case chat.Audio:
		return "audio"
	case chat.Video:
		return "video"
	case chat.Custom:
		return "custom"
	}
	return "other"
}

func (s *Server) PullMessages(ctx context.Context, r *chatv1.PullMessagesRequest) (*chatv1.PullMessagesResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	res, err := s.Chats.Pull(ctx, caller, r.GetConversationId(), r.GetFromSeq(), int(r.GetLimit()), r.GetDirection() == chatv1.Direction_DIRECTION_BACKWARD)
	if err != nil {
		return nil, err
	}
	return wire.Pull(res), nil
}

func (s *Server) SearchMessages(ctx context.Context, r *chatv1.SearchMessagesRequest) (*chatv1.SearchMessagesResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	in, err := wire.SearchInput(r)
	if err != nil {
		return nil, err
	}
	start := time.Now()
	found, next, err := s.Chats.Search(ctx, caller, in)
	s.Metrics.Search(ctx, "http", time.Since(start), err)
	if err != nil {
		return nil, err
	}
	return wire.Found(found, next), nil
}

func (s *Server) MarkRead(ctx context.Context, r *chatv1.MarkReadRequest) (*chatv1.MarkReadResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	seq, unread, err := s.Chats.MarkRead(ctx, caller, r.GetConversationId(), r.GetSeq())
	if err != nil {
		return nil, err
	}
	return &chatv1.MarkReadResponse{ReadSeq: seq, UnreadCount: unread}, nil
}

func (s *Server) ClearHistory(ctx context.Context, r *chatv1.ClearHistoryRequest) (*chatv1.ClearHistoryResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	cleared, err := s.Chats.ClearHistory(ctx, caller, r.GetConversationId(), r.GetThroughSeq())
	if err != nil {
		return nil, err
	}
	return wire.Cleared(cleared), nil
}

func (s *Server) Typing(ctx context.Context, r *chatv1.TypingRequest) (*chatv1.TypingResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	return &chatv1.TypingResponse{}, s.Chats.Typing(ctx, caller, r.GetConversationId(), r.GetTyping())
}

func (s *Server) Sync(ctx context.Context, r *chatv1.SyncRequest) (*chatv1.SyncResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	start := time.Now()
	res, err := s.Chats.Sync(ctx, caller, r.GetCursor(), int(r.GetLimit()))
	s.Metrics.Sync(ctx, "http", time.Since(start), err)
	if err != nil {
		return nil, err
	}
	return wire.Sync(res), nil
}

func (s *Server) RecallMessage(ctx context.Context, r *chatv1.RecallMessageRequest) (*chatv1.RecallMessageResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	m, err := s.Chats.Recall(ctx, caller, r.GetConversationId(), r.GetSeq())
	if err != nil {
		return nil, err
	}
	return &chatv1.RecallMessageResponse{Event: wire.Message(m)}, nil
}

func (s *Server) EditMessage(ctx context.Context, r *chatv1.EditMessageRequest) (*chatv1.EditMessageResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	m, err := s.Chats.Edit(ctx, caller, r.GetConversationId(), r.GetSeq(), wire.Edit(r))
	if err != nil {
		return nil, err
	}
	return &chatv1.EditMessageResponse{Event: wire.Message(m)}, nil
}

func (s *Server) AddReaction(ctx context.Context, r *chatv1.AddReactionRequest) (*chatv1.AddReactionResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	res, err := s.Chats.AddReaction(ctx, caller, r.GetConversationId(), r.GetSeq(), r.GetEmoji())
	if err != nil {
		return nil, err
	}
	event, counts := wire.Reacted(res)
	return &chatv1.AddReactionResponse{Event: event, Reactions: counts}, nil
}

func (s *Server) RemoveReaction(ctx context.Context, r *chatv1.RemoveReactionRequest) (*chatv1.RemoveReactionResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	res, err := s.Chats.RemoveReaction(ctx, caller, r.GetConversationId(), r.GetSeq(), r.GetEmoji())
	if err != nil {
		return nil, err
	}
	event, counts := wire.Reacted(res)
	return &chatv1.RemoveReactionResponse{Event: event, Reactions: counts}, nil
}

func (s *Server) ListReactions(ctx context.Context, r *chatv1.ListReactionsRequest) (*chatv1.ListReactionsResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	list, next, err := s.Chats.ListReactions(ctx, caller, r.GetConversationId(), r.GetSeq(), r.GetEmoji(), int(r.GetPageSize()), r.GetPageToken())
	if err != nil {
		return nil, err
	}
	return wire.Reactions(list, next), nil
}

func (s *Server) CreateDirectConversation(ctx context.Context, r *chatv1.CreateDirectConversationRequest) (*chatv1.Conversation, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	v, err := s.Chats.CreateDirect(ctx, caller, r.GetPeerId())
	if err != nil {
		return nil, err
	}
	return wire.Conversation(v), nil
}

func (s *Server) CreateGroup(ctx context.Context, r *chatv1.CreateGroupRequest) (*chatv1.Conversation, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	v, err := s.Chats.CreateGroup(ctx, caller, chats.GroupInput{Name: r.GetName(), AvatarKey: r.GetAvatarKey(), MemberIDs: r.GetMemberIds()})
	if err != nil {
		return nil, err
	}
	return wire.Conversation(v), nil
}

func (s *Server) GetConversation(ctx context.Context, r *chatv1.GetConversationRequest) (*chatv1.Conversation, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	v, err := s.Chats.GetView(ctx, caller, r.GetConversationId(), r.GetIncludeSummary())
	if err != nil {
		return nil, err
	}
	return wire.Conversation(v), nil
}

func (s *Server) ListConversations(ctx context.Context, r *chatv1.ListConversationsRequest) (*chatv1.ListConversationsResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	views, next, err := s.Chats.ListViews(ctx, caller, chats.ListQuery{
		Size: int(r.GetPageSize()), Token: r.GetPageToken(), Order: wire.Order(r.GetOrder()), Summary: r.GetIncludeSummary(),
		Filter: wire.Filter(r),
	})
	if err != nil {
		return nil, err
	}
	return &chatv1.ListConversationsResponse{Conversations: wire.Conversations(views), NextPageToken: next}, nil
}

func (s *Server) UpdateGroup(ctx context.Context, r *chatv1.UpdateGroupRequest) (*chatv1.Conversation, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	v, err := s.Chats.UpdateGroup(ctx, caller, r.GetConversationId(), r.Name, r.AvatarKey)
	if err != nil {
		return nil, err
	}
	return wire.Conversation(v), nil
}

func (s *Server) DisbandGroup(ctx context.Context, r *chatv1.DisbandGroupRequest) (*chatv1.DisbandGroupResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	return &chatv1.DisbandGroupResponse{}, s.Chats.Disband(ctx, caller, r.GetConversationId())
}

func (s *Server) HideConversation(ctx context.Context, r *chatv1.HideConversationRequest) (*chatv1.HideConversationResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	return &chatv1.HideConversationResponse{}, s.Chats.Hide(ctx, caller, r.GetConversationId())
}

func (s *Server) SetMuted(ctx context.Context, r *chatv1.SetMutedRequest) (*chatv1.SetMutedResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	return &chatv1.SetMutedResponse{}, s.Chats.SetMuted(ctx, caller, r.GetConversationId(), r.GetMuted())
}

func (s *Server) SetPinned(ctx context.Context, r *chatv1.SetPinnedRequest) (*chatv1.SetPinnedResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	at, err := s.Chats.SetPinned(ctx, caller, r.GetConversationId(), r.GetPinned())
	if err != nil {
		return nil, err
	}
	return &chatv1.SetPinnedResponse{PinTime: wire.Timestamp(at)}, nil
}

func (s *Server) ListMembers(ctx context.Context, r *chatv1.ListMembersRequest) (*chatv1.ListMembersResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	members, next, err := s.Chats.ListMembers(ctx, caller, r.GetConversationId(), int(r.GetPageSize()), r.GetPageToken())
	if err != nil {
		return nil, err
	}
	return &chatv1.ListMembersResponse{Members: wire.Members(members), NextPageToken: next}, nil
}

func (s *Server) AddMembers(ctx context.Context, r *chatv1.AddMembersRequest) (*chatv1.AddMembersResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	added, err := s.Chats.AddMembers(ctx, caller, r.GetConversationId(), r.GetUserIds())
	if err != nil {
		return nil, err
	}
	return &chatv1.AddMembersResponse{AddedIds: added}, nil
}

func (s *Server) RemoveMember(ctx context.Context, r *chatv1.RemoveMemberRequest) (*chatv1.RemoveMemberResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	return &chatv1.RemoveMemberResponse{}, s.Chats.RemoveMember(ctx, caller, r.GetConversationId(), r.GetUserId())
}

func (s *Server) LeaveConversation(ctx context.Context, r *chatv1.LeaveConversationRequest) (*chatv1.LeaveConversationResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	return &chatv1.LeaveConversationResponse{}, s.Chats.Leave(ctx, caller, r.GetConversationId())
}

func (s *Server) SetMemberRole(ctx context.Context, r *chatv1.SetMemberRoleRequest) (*chatv1.SetMemberRoleResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	return &chatv1.SetMemberRoleResponse{}, s.Chats.SetRole(ctx, caller, r.GetConversationId(), r.GetUserId(), chat.Enum[chat.Role](r.GetRole()))
}

func (s *Server) TransferOwnership(ctx context.Context, r *chatv1.TransferOwnershipRequest) (*chatv1.TransferOwnershipResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	return &chatv1.TransferOwnershipResponse{}, s.Chats.Transfer(ctx, caller, r.GetConversationId(), r.GetUserId())
}

func (s *Server) SetMemberSilence(ctx context.Context, r *chatv1.SetMemberSilenceRequest) (*chatv1.SetMemberSilenceResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	until, err := wire.SilenceUntil(r)
	if err != nil {
		return nil, err
	}
	return &chatv1.SetMemberSilenceResponse{}, s.Chats.SetMemberSilence(ctx, caller, r.GetConversationId(), r.GetUserId(), until)
}

func (s *Server) SetGroupSilence(ctx context.Context, r *chatv1.SetGroupSilenceRequest) (*chatv1.Conversation, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	v, err := s.Chats.SetGroupSilence(ctx, caller, r.GetConversationId(), r.GetSilenceAll())
	if err != nil {
		return nil, err
	}
	return wire.Conversation(v), nil
}

func (s *Server) CreateUpload(ctx context.Context, r *chatv1.CreateUploadRequest) (*chatv1.CreateUploadResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	u, err := s.Chats.CreateUpload(ctx, caller, wire.UploadInput(r))
	if err != nil {
		return nil, err
	}
	return wire.Upload(u), nil
}

func (s *Server) GetDownloadURL(ctx context.Context, r *chatv1.GetDownloadURLRequest) (*chatv1.GetDownloadURLResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	url, expires, err := s.Chats.DownloadURL(ctx, caller, r.GetConversationId(), r.GetKey())
	if err != nil {
		return nil, err
	}
	return &chatv1.GetDownloadURLResponse{Url: url, ExpireTime: wire.Timestamp(expires)}, nil
}

func (s *Server) StartStream(ctx context.Context, r *chatv1.StartStreamRequest) (*chatv1.StartStreamResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	st, duplicate, err := s.Chats.StartStream(ctx, caller, wire.StreamInput(r))
	if err != nil {
		return nil, err
	}
	return &chatv1.StartStreamResponse{Stream: wire.Stream(st), Duplicate: duplicate}, nil
}

func (s *Server) AppendStream(ctx context.Context, r *chatv1.AppendStreamRequest) (*chatv1.AppendStreamResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	a, err := s.Chats.AppendStream(ctx, caller, r.GetConversationId(), r.GetStreamId(), int(r.GetIndex()), r.GetText())
	if err != nil {
		return nil, err
	}
	return wire.Appended(a), nil
}

func (s *Server) FinishStream(ctx context.Context, r *chatv1.FinishStreamRequest) (*chatv1.FinishStreamResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	m, duplicate, err := s.Chats.FinishStream(ctx, caller, r.GetConversationId(), r.GetStreamId(), int(r.GetNextIndex()))
	if err != nil {
		return nil, err
	}
	if !duplicate {
		s.Metrics.Sent(ctx, KindName(m.Kind), "http")
	}
	return &chatv1.FinishStreamResponse{Message: wire.Message(m), Duplicate: duplicate}, nil
}

func (s *Server) AbortStream(ctx context.Context, r *chatv1.AbortStreamRequest) (*chatv1.Stream, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	st, err := s.Chats.AbortStream(ctx, caller, r.GetConversationId(), r.GetStreamId())
	if err != nil {
		return nil, err
	}
	return wire.Stream(st), nil
}

func (s *Server) ListStreams(ctx context.Context, r *chatv1.ListStreamsRequest) (*chatv1.ListStreamsResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	list, err := s.Chats.Streams(ctx, caller, r.GetConversationId())
	if err != nil {
		return nil, err
	}
	return &chatv1.ListStreamsResponse{Streams: wire.Streams(list)}, nil
}

func (s *Server) GetStream(ctx context.Context, r *chatv1.GetStreamRequest) (*chatv1.Stream, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	st, err := s.Chats.GetStream(ctx, caller, r.GetConversationId(), r.GetStreamId())
	if err != nil {
		return nil, err
	}
	return wire.Stream(st), nil
}
