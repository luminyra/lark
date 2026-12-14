// Package rpc serves lark.chat.v1.ChatService over gRPC and, through
// trans's gateway, HTTP/JSON, for callers with a ward access token.
package rpc

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"time"

	"github.com/luminyra/errs"
	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/lark/internal/adapter/meter"
	"github.com/luminyra/lark/internal/adapter/wire"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/seal"
	"github.com/luminyra/trans"
	"github.com/luminyra/trans/rpc/mw"
)

// ErrorDomain qualifies lark's error reasons.
const ErrorDomain trans.Domain = "lark.luminyra.dev"

var errNoApp = ErrorDomain.Error(trans.PermissionDenied, "LARK_UNKNOWN_APP", "The token is for no app that lark serves.")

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

// Auth finds the caller of an authenticated call from ward's claims.
type Auth struct {
	// Apps are the app IDs lark serves; the first that a token's audience
	// names is the caller's app.
	Apps []string
}

// Caller returns the caller of a call that seal authenticated.
func (a Auth) Caller(ctx context.Context) (chats.Caller, error) {
	claims, ok := seal.FromContext(ctx)
	if !ok {
		return chats.Caller{}, errNoApp
	}
	c := chats.Caller{User: claims.Subject}
	for _, aud := range claims.Audience {
		if slices.Contains(a.Apps, aud) {
			c.App = aud
			break
		}
	}
	if c.App == "" {
		return chats.Caller{}, errNoApp
	}
	c.Session = rawString(claims.Raw, "sid")
	c.Device = rawString(claims.Raw, "device_id")
	c.Platform = rawString(claims.Raw, "platform")
	return c, nil
}

func rawString(raw map[string]json.RawMessage, key string) string {
	var s string
	_ = json.Unmarshal(raw[key], &s)
	return s
}

// Middleware returns the server's middleware: authentication with
// ward's access tokens, the request log and the error mapping.
func Middleware(verifier *seal.Verifier, logger *slog.Logger) []mw.Server {
	return []mw.Server{
		mw.Authenticate(verifier.Authenticate),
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
	m, err := s.Chats.Edit(ctx, caller, r.GetConversationId(), r.GetSeq(), r.GetText())
	if err != nil {
		return nil, err
	}
	return &chatv1.EditMessageResponse{Event: wire.Message(m)}, nil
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
	v, err := s.Chats.Get(ctx, caller, r.GetConversationId())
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
	views, next, err := s.Chats.List(ctx, caller, int(r.GetPageSize()), r.GetPageToken())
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
	return &chatv1.SetMemberRoleResponse{}, s.Chats.SetRole(ctx, caller, r.GetConversationId(), r.GetUserId(), chat.Role(r.GetRole()))
}

func (s *Server) TransferOwnership(ctx context.Context, r *chatv1.TransferOwnershipRequest) (*chatv1.TransferOwnershipResponse, error) {
	caller, err := s.Auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	return &chatv1.TransferOwnershipResponse{}, s.Chats.Transfer(ctx, caller, r.GetConversationId(), r.GetUserId())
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
