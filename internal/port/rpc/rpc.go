// Package rpc serves lark.chat.v1.ChatService over gRPC and, through
// trans's gateway, HTTP/JSON, for callers with a ward access token,
// lark.chat.v1.AdminService for the apps' backends, and
// lark.admin.v1.AdminService for the operators who use the console.
package rpc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/luminyra/dock/httptools"
	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/application/settings"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/lark/internal/port/api"
	"github.com/luminyra/seal"
	"github.com/luminyra/trans"
	"github.com/luminyra/trans/rpc/mw"
	ward "github.com/luminyra/ward/sdk/go"
	"github.com/luminyra/ward/sdk/go/apps"
)

// ErrorDomain qualifies lark's error reasons.
const ErrorDomain trans.Domain = "lark.luminyra.dev"

var (
	errNoApp      = ErrorDomain.Error(trans.PermissionDenied, "LARK_UNKNOWN_APP", "The token is for no app that lark serves.")
	errNotUser    = ErrorDomain.Error(trans.PermissionDenied, "LARK_NOT_A_USER", "An admin key acts for an app, not for a user.")
	errUnknownKey = ErrorDomain.Error(trans.Unauthenticated, "LARK_UNAUTHENTICATED", "The key is not one of lark's.")
	errNotAdmin   = ErrorDomain.Error(trans.PermissionDenied, "LARK_NOT_ADMIN", "Only an app's admin key may do that.")
)

// AdminScope is what every method of AdminService requires, and what a key of
// an app's backends, as settings.CreateKey makes them, grants.
const AdminScope = "lark.admin"

// toPublic turns lark's domain errors into trans errors, whose reason is
// the error's LARK_ code and whose message is its public one. Other errors
// pass, and trans hides them.
var toPublic = ErrorDomain.MapCodes(map[string]trans.Code{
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
	"LARK_GROUP_DISBANDED":        trans.FailedPrecondition,
	"LARK_CONTENT_REJECTED":       trans.InvalidArgument,
	"LARK_RATE_LIMITED":           trans.ResourceExhausted,
	"LARK_TOO_LARGE":              trans.InvalidArgument,
	"LARK_INVALID_ARGUMENT":       trans.InvalidArgument,
	"LARK_INVALID_CURSOR":         trans.InvalidArgument,
	"LARK_CURSOR_EXPIRED":         trans.FailedPrecondition,
	"LARK_UPLOADS_UNAVAILABLE":    trans.FailedPrecondition,
	"LARK_UPLOAD_REFUSED":         trans.InvalidArgument,
	"LARK_UPLOAD_LIMIT":           trans.ResourceExhausted,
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
	"LARK_REPORTS_UNAVAILABLE":    trans.FailedPrecondition,
	"LARK_NOT_REPORTABLE":         trans.FailedPrecondition,
	"LARK_REPORT_NOT_FOUND":       trans.NotFound,
	"LARK_REPORT_SETTLED":         trans.FailedPrecondition,
	"LARK_REPORT_EXPIRED":         trans.FailedPrecondition,
	"LARK_MEMBER_NOT_FOUND":       trans.NotFound,
	"LARK_LAST_MEMBER":            trans.FailedPrecondition,
	"LARK_APP_NOT_FOUND":          trans.NotFound,
	"LARK_KEY_NOT_FOUND":          trans.NotFound,
	"LARK_PUSH_NOT_FOUND":         trans.NotFound,
	"LARK_UNKNOWN_APP":            trans.PermissionDenied,
	"LARK_APP_EXISTS":             trans.AlreadyExists,
	"LARK_APP_IN_USE":             trans.FailedPrecondition,
	"LARK_APP_UNUSABLE":           trans.Unavailable,
	"LARK_SETTINGS_CHANGED":       trans.Aborted,
	"LARK_WARD_UNAVAILABLE":       trans.Unavailable,
	"LARK_INTERNAL_ADDRESS":       trans.InvalidArgument,
})

// ForwardHeaders are the headers that the HTTP gateway passes on to the RPCs:
// a gateway's signed identity, and that an operator's call came over MCP, from
// which client.
var ForwardHeaders = append(slices.Clone(ward.GatewayHeaders), httptools.HeaderVia, httptools.HeaderClient)

// Apps are the apps that lark serves at the moment, as *live.Settings.
type Apps interface {
	// Serve returns nil when lark serves an app now, chat.ErrAppUnusable when
	// it cannot, and chat.ErrAppNotFound when it does not.
	Serve(app string) error
	// Key returns the app whose key has the digest that apps.KeyDigest makes.
	Key(digest string) (app string, ok bool)
}

// Verifier checks the access tokens of the apps that lark serves, or the
// Identity-* headers that a gateway signed, as *apps.Verifier of ward's SDK.
type Verifier interface {
	Authenticate(ctx context.Context, authorization string) (context.Context, error)
}

// Auth authenticates calls and finds their caller: an app's backend by one of
// the app's keys, and a user by the Identity-* headers that quay signed or by
// ward's access token.
type Auth struct {
	Apps     Apps
	Verifier Verifier
}

// serve returns why lark does not serve an app now, as callers are told.
func (a Auth) serve(app string) error {
	err := a.Apps.Serve(app)
	if errors.Is(err, chat.ErrAppNotFound) {
		return errNoApp
	}
	return err
}

type adminKey struct{}

// isAdminKey reports whether an Authorization value carries an admin key
// rather than an access token.
func isAdminKey(authorization string) bool {
	scheme, token, ok := strings.Cut(authorization, " ")
	return ok && strings.EqualFold(scheme, "Bearer") && strings.HasPrefix(token, settings.KeyPrefix+"_")
}

// Authenticate fits mw.Authenticate: it verifies an admin key itself and
// leaves other calls to Verifier, from whose context ward.FromContext reads
// the caller.
func (a Auth) Authenticate(ctx context.Context, authorization string) (context.Context, error) {
	if !isAdminKey(authorization) {
		ctx, err := a.Verifier.Authenticate(ctx, authorization)
		if errors.Is(err, apps.ErrNotServed) {
			err = fmt.Errorf("%w: %w", errNoApp, err)
		}
		return ctx, err
	}
	_, key, _ := strings.Cut(authorization, " ")
	// The digest of a random key tells nothing of the key, so that looking it up
	// needs no constant time.
	app, ok := a.Apps.Key(apps.KeyDigest(key))
	if !ok {
		return ctx, errUnknownKey
	}
	if err := toPublic(a.serve(app)); err != nil {
		return ctx, err
	}
	// No user identity: the ChatService methods refuse the call.
	ctx = seal.WithClaims(ctx, &seal.Claims{Subject: app, Tenant: app, Scopes: []string{AdminScope}})
	return context.WithValue(ctx, adminKey{}, chats.Admin{App: app}), nil
}

// Caller returns the user who made an authenticated call. A call made
// with an admin key has none.
func (a Auth) Caller(ctx context.Context) (chats.Caller, error) {
	if _, ok := ctx.Value(adminKey{}).(chats.Admin); ok {
		return chats.Caller{}, errNotUser
	}
	id, ok := ward.FromContext(ctx)
	if !ok {
		return chats.Caller{}, errNoApp
	}
	if err := a.serve(id.AppID); err != nil {
		return chats.Caller{}, err
	}
	return chats.Caller{App: id.AppID, User: id.UserID, Session: id.SessionID, Device: id.DeviceID, Platform: id.Platform}, nil
}

// Admin returns the app backend that made a call with an admin key.
func (a Auth) Admin(ctx context.Context) (chats.Admin, error) {
	admin, ok := ctx.Value(adminKey{}).(chats.Admin)
	if !ok {
		return chats.Admin{}, errNotAdmin
	}
	return admin, nil
}

// Middleware returns the server's middleware: authentication, the request
// log and the error mapping. operators, when not nil, has its own for the
// console's service, whose credentials work nowhere else and which takes no
// others.
func Middleware(auth Auth, operators *Operators, logger *slog.Logger) []mw.Server {
	calls := []mw.Server{
		mw.Authenticate(auth.Authenticate),
		mw.Log(logger, mw.LogConfig{}),
		mw.Authorize(seal.RequireScopes),
		mw.MapErrors(toPublic),
	}
	if operators == nil {
		return calls
	}
	return []mw.Server{mw.UnaryService(operatorPrefix, operators.middleware(logger), calls, errNotOperator)}
}

// Server serves ChatService with API, as the user that Auth finds.
type Server struct {
	chatv1.UnimplementedChatServiceServer
	API  *api.API
	Auth Auth
}

var _ chatv1.ChatServiceServer = (*Server)(nil)

// call runs method as the user who made the call.
func call[In, Out any](ctx context.Context, auth Auth, r In, method func(context.Context, chats.Caller, In) (*Out, error)) (*Out, error) {
	caller, err := auth.Caller(ctx)
	if err != nil {
		return nil, err
	}
	return method(ctx, caller, r)
}

func (s *Server) SendMessage(ctx context.Context, r *chatv1.SendMessageRequest) (*chatv1.SendMessageResponse, error) {
	return call(ctx, s.Auth, r, s.API.SendMessage)
}

func (s *Server) PullMessages(ctx context.Context, r *chatv1.PullMessagesRequest) (*chatv1.PullMessagesResponse, error) {
	return call(ctx, s.Auth, r, s.API.PullMessages)
}

func (s *Server) SearchMessages(ctx context.Context, r *chatv1.SearchMessagesRequest) (*chatv1.SearchMessagesResponse, error) {
	return call(ctx, s.Auth, r, s.API.SearchMessages)
}

func (s *Server) MarkRead(ctx context.Context, r *chatv1.MarkReadRequest) (*chatv1.MarkReadResponse, error) {
	return call(ctx, s.Auth, r, s.API.MarkRead)
}

func (s *Server) MarkUnread(ctx context.Context, r *chatv1.MarkUnreadRequest) (*chatv1.MarkUnreadResponse, error) {
	return call(ctx, s.Auth, r, s.API.MarkUnread)
}

func (s *Server) ClearHistory(ctx context.Context, r *chatv1.ClearHistoryRequest) (*chatv1.ClearHistoryResponse, error) {
	return call(ctx, s.Auth, r, s.API.ClearHistory)
}

func (s *Server) Typing(ctx context.Context, r *chatv1.TypingRequest) (*chatv1.TypingResponse, error) {
	return call(ctx, s.Auth, r, s.API.Typing)
}

func (s *Server) Sync(ctx context.Context, r *chatv1.SyncRequest) (*chatv1.SyncResponse, error) {
	return call(ctx, s.Auth, r, s.API.Sync)
}

func (s *Server) RecallMessage(ctx context.Context, r *chatv1.RecallMessageRequest) (*chatv1.RecallMessageResponse, error) {
	return call(ctx, s.Auth, r, s.API.RecallMessage)
}

func (s *Server) EditMessage(ctx context.Context, r *chatv1.EditMessageRequest) (*chatv1.EditMessageResponse, error) {
	return call(ctx, s.Auth, r, s.API.EditMessage)
}

func (s *Server) ReportMessages(ctx context.Context, r *chatv1.ReportMessagesRequest) (*chatv1.ReportMessagesResponse, error) {
	return call(ctx, s.Auth, r, s.API.ReportMessages)
}

func (s *Server) AddReaction(ctx context.Context, r *chatv1.AddReactionRequest) (*chatv1.AddReactionResponse, error) {
	return call(ctx, s.Auth, r, s.API.AddReaction)
}

func (s *Server) RemoveReaction(ctx context.Context, r *chatv1.RemoveReactionRequest) (*chatv1.RemoveReactionResponse, error) {
	return call(ctx, s.Auth, r, s.API.RemoveReaction)
}

func (s *Server) ListReactions(ctx context.Context, r *chatv1.ListReactionsRequest) (*chatv1.ListReactionsResponse, error) {
	return call(ctx, s.Auth, r, s.API.ListReactions)
}

func (s *Server) CreateDirectConversation(ctx context.Context, r *chatv1.CreateDirectConversationRequest) (*chatv1.Conversation, error) {
	return call(ctx, s.Auth, r, s.API.CreateDirectConversation)
}

func (s *Server) CreateGroup(ctx context.Context, r *chatv1.CreateGroupRequest) (*chatv1.Conversation, error) {
	return call(ctx, s.Auth, r, s.API.CreateGroup)
}

func (s *Server) GetConversation(ctx context.Context, r *chatv1.GetConversationRequest) (*chatv1.Conversation, error) {
	return call(ctx, s.Auth, r, s.API.GetConversation)
}

func (s *Server) ListConversations(ctx context.Context, r *chatv1.ListConversationsRequest) (*chatv1.ListConversationsResponse, error) {
	return call(ctx, s.Auth, r, s.API.ListConversations)
}

func (s *Server) UpdateGroup(ctx context.Context, r *chatv1.UpdateGroupRequest) (*chatv1.Conversation, error) {
	return call(ctx, s.Auth, r, s.API.UpdateGroup)
}

func (s *Server) DisbandGroup(ctx context.Context, r *chatv1.DisbandGroupRequest) (*chatv1.DisbandGroupResponse, error) {
	return call(ctx, s.Auth, r, s.API.DisbandGroup)
}

func (s *Server) UnhideConversation(ctx context.Context, r *chatv1.UnhideConversationRequest) (*chatv1.UnhideConversationResponse, error) {
	return call(ctx, s.Auth, r, s.API.UnhideConversation)
}

func (s *Server) HideConversation(ctx context.Context, r *chatv1.HideConversationRequest) (*chatv1.HideConversationResponse, error) {
	return call(ctx, s.Auth, r, s.API.HideConversation)
}

func (s *Server) SetMuted(ctx context.Context, r *chatv1.SetMutedRequest) (*chatv1.SetMutedResponse, error) {
	return call(ctx, s.Auth, r, s.API.SetMuted)
}

func (s *Server) SetPinned(ctx context.Context, r *chatv1.SetPinnedRequest) (*chatv1.SetPinnedResponse, error) {
	return call(ctx, s.Auth, r, s.API.SetPinned)
}

func (s *Server) ListMembers(ctx context.Context, r *chatv1.ListMembersRequest) (*chatv1.ListMembersResponse, error) {
	return call(ctx, s.Auth, r, s.API.ListMembers)
}

func (s *Server) AddMembers(ctx context.Context, r *chatv1.AddMembersRequest) (*chatv1.AddMembersResponse, error) {
	return call(ctx, s.Auth, r, s.API.AddMembers)
}

func (s *Server) RemoveMember(ctx context.Context, r *chatv1.RemoveMemberRequest) (*chatv1.RemoveMemberResponse, error) {
	return call(ctx, s.Auth, r, s.API.RemoveMember)
}

func (s *Server) LeaveConversation(ctx context.Context, r *chatv1.LeaveConversationRequest) (*chatv1.LeaveConversationResponse, error) {
	return call(ctx, s.Auth, r, s.API.LeaveConversation)
}

func (s *Server) SetMemberRole(ctx context.Context, r *chatv1.SetMemberRoleRequest) (*chatv1.SetMemberRoleResponse, error) {
	return call(ctx, s.Auth, r, s.API.SetMemberRole)
}

func (s *Server) TransferOwnership(ctx context.Context, r *chatv1.TransferOwnershipRequest) (*chatv1.TransferOwnershipResponse, error) {
	return call(ctx, s.Auth, r, s.API.TransferOwnership)
}

func (s *Server) SetMemberSilence(ctx context.Context, r *chatv1.SetMemberSilenceRequest) (*chatv1.SetMemberSilenceResponse, error) {
	return call(ctx, s.Auth, r, s.API.SetMemberSilence)
}

func (s *Server) SetGroupSilence(ctx context.Context, r *chatv1.SetGroupSilenceRequest) (*chatv1.Conversation, error) {
	return call(ctx, s.Auth, r, s.API.SetGroupSilence)
}

func (s *Server) GetRules(ctx context.Context, r *chatv1.GetRulesRequest) (*chatv1.Rules, error) {
	return call(ctx, s.Auth, r, s.API.GetRules)
}

func (s *Server) GetNotificationSettings(ctx context.Context, r *chatv1.GetNotificationSettingsRequest) (*chatv1.NotificationSettings, error) {
	return call(ctx, s.Auth, r, s.API.GetNotificationSettings)
}

func (s *Server) UpdateNotificationSettings(ctx context.Context, r *chatv1.UpdateNotificationSettingsRequest) (*chatv1.NotificationSettings, error) {
	return call(ctx, s.Auth, r, s.API.UpdateNotificationSettings)
}

func (s *Server) CreateUpload(ctx context.Context, r *chatv1.CreateUploadRequest) (*chatv1.CreateUploadResponse, error) {
	return call(ctx, s.Auth, r, s.API.CreateUpload)
}

func (s *Server) GetDownloadURL(ctx context.Context, r *chatv1.GetDownloadURLRequest) (*chatv1.GetDownloadURLResponse, error) {
	return call(ctx, s.Auth, r, s.API.GetDownloadURL)
}

func (s *Server) StartStream(ctx context.Context, r *chatv1.StartStreamRequest) (*chatv1.StartStreamResponse, error) {
	return call(ctx, s.Auth, r, s.API.StartStream)
}

func (s *Server) AppendStream(ctx context.Context, r *chatv1.AppendStreamRequest) (*chatv1.AppendStreamResponse, error) {
	return call(ctx, s.Auth, r, s.API.AppendStream)
}

func (s *Server) FinishStream(ctx context.Context, r *chatv1.FinishStreamRequest) (*chatv1.FinishStreamResponse, error) {
	return call(ctx, s.Auth, r, s.API.FinishStream)
}

func (s *Server) AbortStream(ctx context.Context, r *chatv1.AbortStreamRequest) (*chatv1.Stream, error) {
	return call(ctx, s.Auth, r, s.API.AbortStream)
}

func (s *Server) ListStreams(ctx context.Context, r *chatv1.ListStreamsRequest) (*chatv1.ListStreamsResponse, error) {
	return call(ctx, s.Auth, r, s.API.ListStreams)
}

func (s *Server) GetStream(ctx context.Context, r *chatv1.GetStreamRequest) (*chatv1.Stream, error) {
	return call(ctx, s.Auth, r, s.API.GetStream)
}
