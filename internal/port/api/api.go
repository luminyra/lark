// Package api answers the requests of lark.chat.v1.ChatService for a caller
// that a port authenticated: rpc over gRPC and HTTP/JSON, socket over the
// connections of pier.
package api

import (
	"context"
	"time"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/lark/internal/adapter/meter"
	"github.com/luminyra/lark/internal/adapter/wire"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
)

// API implements the methods of ChatService with the use cases.
type API struct {
	Chats   *chats.Service
	Metrics *meter.Metrics
	// Transport labels the metrics of the port: http or socket.
	Transport string
	// PageBytes bounds the lists of one answer. A page with more ends sooner
	// than asked for, and the next one goes on from there; one item is always
	// there. Zero is DefaultPageBytes.
	PageBytes int
}

func (a *API) SendMessage(ctx context.Context, caller chats.Caller, r *chatv1.SendMessageRequest) (*chatv1.SendMessageResponse, error) {
	m, duplicate, err := a.Chats.Send(ctx, caller, wire.Draft(r))
	if err != nil {
		return nil, err
	}
	if !duplicate {
		a.Metrics.Sent(ctx, kindName(m.Kind), a.Transport)
	}
	return &chatv1.SendMessageResponse{Message: wire.Message(m), Duplicate: duplicate}, nil
}

func (a *API) MarkRead(ctx context.Context, caller chats.Caller, r *chatv1.MarkReadRequest) (*chatv1.MarkReadResponse, error) {
	seq, unread, err := a.Chats.MarkRead(ctx, caller, r.GetConversationId(), r.GetSeq())
	if err != nil {
		return nil, err
	}
	return &chatv1.MarkReadResponse{ReadSeq: seq, UnreadCount: unread}, nil
}

func (a *API) MarkUnread(ctx context.Context, caller chats.Caller, r *chatv1.MarkUnreadRequest) (*chatv1.MarkUnreadResponse, error) {
	return &chatv1.MarkUnreadResponse{}, a.Chats.MarkUnread(ctx, caller, r.GetConversationId())
}

func (a *API) ClearHistory(ctx context.Context, caller chats.Caller, r *chatv1.ClearHistoryRequest) (*chatv1.ClearHistoryResponse, error) {
	cleared, err := a.Chats.ClearHistory(ctx, caller, r.GetConversationId(), r.GetThroughSeq())
	if err != nil {
		return nil, err
	}
	return wire.Cleared(cleared), nil
}

func (a *API) Typing(ctx context.Context, caller chats.Caller, r *chatv1.TypingRequest) (*chatv1.TypingResponse, error) {
	return &chatv1.TypingResponse{}, a.Chats.Typing(ctx, caller, r.GetConversationId(), r.GetTyping())
}

func (a *API) Sync(ctx context.Context, caller chats.Caller, r *chatv1.SyncRequest) (*chatv1.SyncResponse, error) {
	start := time.Now()
	res, err := page(r.GetLimit(), func(limit int) (*chatv1.SyncResponse, error) {
		res, err := a.Chats.Sync(ctx, caller, r.GetCursor(), limit)
		if err != nil {
			return nil, err
		}
		return wire.Sync(res), nil
	}, func(res *chatv1.SyncResponse) (int, int) {
		// The limit is one for both lists, and each has half of the bytes.
		of := max(len(res.GetChanges()), len(res.GetConversations()))
		changes, active := fitting(res.GetChanges(), a.pageBytes()/2), fitting(res.GetConversations(), a.pageBytes()/2)
		fits := of
		if changes < len(res.GetChanges()) {
			fits = min(fits, changes)
		}
		if active < len(res.GetConversations()) {
			fits = min(fits, active)
		}
		return fits, of
	})
	a.Metrics.Sync(ctx, a.Transport, time.Since(start), err)
	return res, err
}

func (a *API) PullMessages(ctx context.Context, caller chats.Caller, r *chatv1.PullMessagesRequest) (*chatv1.PullMessagesResponse, error) {
	return page(r.GetLimit(), func(limit int) (*chatv1.PullMessagesResponse, error) {
		res, err := a.Chats.Pull(ctx, caller, r.GetConversationId(), r.GetFromSeq(), limit, r.GetDirection() == chatv1.Direction_DIRECTION_BACKWARD)
		if err != nil {
			return nil, err
		}
		return wire.Pull(res), nil
	}, func(res *chatv1.PullMessagesResponse) (int, int) {
		return fitting(res.GetMessages(), a.pageBytes()), len(res.GetMessages())
	})
}

func (a *API) SearchMessages(ctx context.Context, caller chats.Caller, r *chatv1.SearchMessagesRequest) (*chatv1.SearchMessagesResponse, error) {
	in, err := wire.SearchInput(r)
	if err != nil {
		return nil, err
	}
	start := time.Now()
	found, next, err := a.Chats.Search(ctx, caller, in)
	a.Metrics.Search(ctx, a.Transport, time.Since(start), err)
	if err != nil {
		return nil, err
	}
	res := wire.Found(found, next)
	// Not by searching again, which counts against the caller's rate.
	if n := fitting(res.GetHits(), a.pageBytes()); n < len(res.GetHits()) {
		res.Hits = res.Hits[:n]
		if res.NextPageToken, err = chats.AfterHit(found[n-1].Message); err != nil {
			return nil, err
		}
	}
	return res, nil
}

func (a *API) RecallMessage(ctx context.Context, caller chats.Caller, r *chatv1.RecallMessageRequest) (*chatv1.RecallMessageResponse, error) {
	m, err := a.Chats.Recall(ctx, caller, r.GetConversationId(), r.GetSeq())
	if err != nil {
		return nil, err
	}
	return &chatv1.RecallMessageResponse{Event: wire.Message(m)}, nil
}

func (a *API) EditMessage(ctx context.Context, caller chats.Caller, r *chatv1.EditMessageRequest) (*chatv1.EditMessageResponse, error) {
	m, err := a.Chats.Edit(ctx, caller, r.GetConversationId(), r.GetSeq(), wire.Edit(r))
	if err != nil {
		return nil, err
	}
	return &chatv1.EditMessageResponse{Event: wire.Message(m)}, nil
}

func (a *API) ReportMessages(ctx context.Context, caller chats.Caller, r *chatv1.ReportMessagesRequest) (*chatv1.ReportMessagesResponse, error) {
	res, err := a.Chats.ReportMessages(ctx, caller, chats.ReportInput{ConversationID: r.GetConversationId(), Seqs: r.GetSeqs(), Kind: r.GetKind(), Note: r.GetNote()})
	if err != nil {
		return nil, err
	}
	return &chatv1.ReportMessagesResponse{ReportId: res.ID, Duplicate: res.Duplicate}, nil
}

func (a *API) AddReaction(ctx context.Context, caller chats.Caller, r *chatv1.AddReactionRequest) (*chatv1.AddReactionResponse, error) {
	res, err := a.Chats.AddReaction(ctx, caller, r.GetConversationId(), r.GetSeq(), r.GetEmoji())
	if err != nil {
		return nil, err
	}
	event, counts := wire.Reacted(res)
	return &chatv1.AddReactionResponse{Event: event, Reactions: counts}, nil
}

func (a *API) RemoveReaction(ctx context.Context, caller chats.Caller, r *chatv1.RemoveReactionRequest) (*chatv1.RemoveReactionResponse, error) {
	res, err := a.Chats.RemoveReaction(ctx, caller, r.GetConversationId(), r.GetSeq(), r.GetEmoji())
	if err != nil {
		return nil, err
	}
	event, counts := wire.Reacted(res)
	return &chatv1.RemoveReactionResponse{Event: event, Reactions: counts}, nil
}

func (a *API) ListReactions(ctx context.Context, caller chats.Caller, r *chatv1.ListReactionsRequest) (*chatv1.ListReactionsResponse, error) {
	return page(r.GetPageSize(), func(size int) (*chatv1.ListReactionsResponse, error) {
		list, next, err := a.Chats.ListReactions(ctx, caller, r.GetConversationId(), r.GetSeq(), r.GetEmoji(), size, r.GetPageToken())
		if err != nil {
			return nil, err
		}
		return wire.Reactions(list, next), nil
	}, func(res *chatv1.ListReactionsResponse) (int, int) {
		return fitting(res.GetReactions(), a.pageBytes()), len(res.GetReactions())
	})
}

func (a *API) CreateDirectConversation(ctx context.Context, caller chats.Caller, r *chatv1.CreateDirectConversationRequest) (*chatv1.Conversation, error) {
	v, err := a.Chats.CreateDirect(ctx, caller, r.GetPeerId())
	if err != nil {
		return nil, err
	}
	return wire.Conversation(v), nil
}

func (a *API) CreateGroup(ctx context.Context, caller chats.Caller, r *chatv1.CreateGroupRequest) (*chatv1.Conversation, error) {
	v, err := a.Chats.CreateGroup(ctx, caller, chats.GroupInput{
		Name: r.GetName(), AvatarKey: r.GetAvatarKey(), MemberIDs: r.GetMemberIds(), ClientGroupID: r.GetClientGroupId(),
	})
	if err != nil {
		return nil, err
	}
	return wire.Conversation(v), nil
}

func (a *API) GetConversation(ctx context.Context, caller chats.Caller, r *chatv1.GetConversationRequest) (*chatv1.Conversation, error) {
	v, err := a.Chats.GetView(ctx, caller, r.GetConversationId(), r.GetIncludeSummary())
	if err != nil {
		return nil, err
	}
	return wire.Conversation(v), nil
}

func (a *API) ListConversations(ctx context.Context, caller chats.Caller, r *chatv1.ListConversationsRequest) (*chatv1.ListConversationsResponse, error) {
	return page(r.GetPageSize(), func(size int) (*chatv1.ListConversationsResponse, error) {
		views, next, err := a.Chats.ListViews(ctx, caller, chats.ListQuery{
			Size: size, Token: r.GetPageToken(), Order: wire.Order(r.GetOrder()), Summary: r.GetIncludeSummary(),
			Filter: wire.Filter(r),
		})
		if err != nil {
			return nil, err
		}
		return &chatv1.ListConversationsResponse{Conversations: wire.Conversations(views), NextPageToken: next}, nil
	}, func(res *chatv1.ListConversationsResponse) (int, int) {
		return fitting(res.GetConversations(), a.pageBytes()), len(res.GetConversations())
	})
}

func (a *API) UpdateGroup(ctx context.Context, caller chats.Caller, r *chatv1.UpdateGroupRequest) (*chatv1.Conversation, error) {
	v, err := a.Chats.UpdateGroup(ctx, caller, r.GetConversationId(), r.Name, r.AvatarKey)
	if err != nil {
		return nil, err
	}
	return wire.Conversation(v), nil
}

func (a *API) DisbandGroup(ctx context.Context, caller chats.Caller, r *chatv1.DisbandGroupRequest) (*chatv1.DisbandGroupResponse, error) {
	return &chatv1.DisbandGroupResponse{}, a.Chats.Disband(ctx, caller, r.GetConversationId())
}

func (a *API) UnhideConversation(ctx context.Context, caller chats.Caller, r *chatv1.UnhideConversationRequest) (*chatv1.UnhideConversationResponse, error) {
	return &chatv1.UnhideConversationResponse{}, a.Chats.Unhide(ctx, caller, r.GetConversationId())
}

func (a *API) HideConversation(ctx context.Context, caller chats.Caller, r *chatv1.HideConversationRequest) (*chatv1.HideConversationResponse, error) {
	return &chatv1.HideConversationResponse{}, a.Chats.Hide(ctx, caller, r.GetConversationId())
}

func (a *API) SetMuted(ctx context.Context, caller chats.Caller, r *chatv1.SetMutedRequest) (*chatv1.SetMutedResponse, error) {
	return &chatv1.SetMutedResponse{}, a.Chats.SetMuted(ctx, caller, r.GetConversationId(), r.GetMuted())
}

func (a *API) SetPinned(ctx context.Context, caller chats.Caller, r *chatv1.SetPinnedRequest) (*chatv1.SetPinnedResponse, error) {
	at, err := a.Chats.SetPinned(ctx, caller, r.GetConversationId(), r.GetPinned())
	if err != nil {
		return nil, err
	}
	return &chatv1.SetPinnedResponse{PinTime: wire.Timestamp(at)}, nil
}

func (a *API) ListMembers(ctx context.Context, caller chats.Caller, r *chatv1.ListMembersRequest) (*chatv1.ListMembersResponse, error) {
	return page(r.GetPageSize(), func(size int) (*chatv1.ListMembersResponse, error) {
		members, next, err := a.Chats.ListMembers(ctx, caller, r.GetConversationId(), size, r.GetPageToken())
		if err != nil {
			return nil, err
		}
		return &chatv1.ListMembersResponse{Members: wire.Members(members), NextPageToken: next}, nil
	}, func(res *chatv1.ListMembersResponse) (int, int) {
		return fitting(res.GetMembers(), a.pageBytes()), len(res.GetMembers())
	})
}

func (a *API) AddMembers(ctx context.Context, caller chats.Caller, r *chatv1.AddMembersRequest) (*chatv1.AddMembersResponse, error) {
	added, err := a.Chats.AddMembers(ctx, caller, r.GetConversationId(), r.GetUserIds())
	if err != nil {
		return nil, err
	}
	return &chatv1.AddMembersResponse{AddedIds: added}, nil
}

func (a *API) RemoveMember(ctx context.Context, caller chats.Caller, r *chatv1.RemoveMemberRequest) (*chatv1.RemoveMemberResponse, error) {
	return &chatv1.RemoveMemberResponse{}, a.Chats.RemoveMember(ctx, caller, r.GetConversationId(), r.GetUserId())
}

func (a *API) LeaveConversation(ctx context.Context, caller chats.Caller, r *chatv1.LeaveConversationRequest) (*chatv1.LeaveConversationResponse, error) {
	return &chatv1.LeaveConversationResponse{}, a.Chats.Leave(ctx, caller, r.GetConversationId())
}

func (a *API) SetMemberRole(ctx context.Context, caller chats.Caller, r *chatv1.SetMemberRoleRequest) (*chatv1.SetMemberRoleResponse, error) {
	return &chatv1.SetMemberRoleResponse{}, a.Chats.SetRole(ctx, caller, r.GetConversationId(), r.GetUserId(), chat.Enum[chat.Role](r.GetRole()))
}

func (a *API) TransferOwnership(ctx context.Context, caller chats.Caller, r *chatv1.TransferOwnershipRequest) (*chatv1.TransferOwnershipResponse, error) {
	return &chatv1.TransferOwnershipResponse{}, a.Chats.Transfer(ctx, caller, r.GetConversationId(), r.GetUserId())
}

func (a *API) GetRules(_ context.Context, caller chats.Caller, _ *chatv1.GetRulesRequest) (*chatv1.Rules, error) {
	return wire.Rules(a.Chats.UserRules(caller)), nil
}

func (a *API) GetNotificationSettings(ctx context.Context, caller chats.Caller, _ *chatv1.GetNotificationSettingsRequest) (*chatv1.NotificationSettings, error) {
	s, err := a.Chats.NotificationSettings(ctx, caller)
	if err != nil {
		return nil, err
	}
	return wire.NotificationSettings(s), nil
}

func (a *API) UpdateNotificationSettings(ctx context.Context, caller chats.Caller, r *chatv1.UpdateNotificationSettingsRequest) (*chatv1.NotificationSettings, error) {
	s, err := a.Chats.UpdateNotificationSettings(ctx, caller, wire.NotificationSettingsInput(r.GetSettings()))
	if err != nil {
		return nil, err
	}
	return wire.NotificationSettings(s), nil
}

func (a *API) CreateUpload(ctx context.Context, caller chats.Caller, r *chatv1.CreateUploadRequest) (*chatv1.CreateUploadResponse, error) {
	u, err := a.Chats.CreateUpload(ctx, caller, wire.UploadInput(r))
	if err != nil {
		return nil, err
	}
	return wire.Upload(u), nil
}

func (a *API) GetDownloadURL(ctx context.Context, caller chats.Caller, r *chatv1.GetDownloadURLRequest) (*chatv1.GetDownloadURLResponse, error) {
	url, expires, err := a.Chats.DownloadURL(ctx, caller, r.GetConversationId(), r.GetKey())
	if err != nil {
		return nil, err
	}
	return &chatv1.GetDownloadURLResponse{Url: url, ExpireTime: wire.Timestamp(expires)}, nil
}

func (a *API) SetMemberSilence(ctx context.Context, caller chats.Caller, r *chatv1.SetMemberSilenceRequest) (*chatv1.SetMemberSilenceResponse, error) {
	until, err := wire.SilenceUntil(r)
	if err != nil {
		return nil, err
	}
	return &chatv1.SetMemberSilenceResponse{}, a.Chats.SetMemberSilence(ctx, caller, r.GetConversationId(), r.GetUserId(), until)
}

func (a *API) SetGroupSilence(ctx context.Context, caller chats.Caller, r *chatv1.SetGroupSilenceRequest) (*chatv1.Conversation, error) {
	v, err := a.Chats.SetGroupSilence(ctx, caller, r.GetConversationId(), r.GetSilenceAll())
	if err != nil {
		return nil, err
	}
	return wire.Conversation(v), nil
}

func (a *API) StartStream(ctx context.Context, caller chats.Caller, r *chatv1.StartStreamRequest) (*chatv1.StartStreamResponse, error) {
	st, duplicate, err := a.Chats.StartStream(ctx, caller, wire.StreamInput(r))
	if err != nil {
		return nil, err
	}
	return &chatv1.StartStreamResponse{Stream: wire.Stream(st), Duplicate: duplicate}, nil
}

func (a *API) AppendStream(ctx context.Context, caller chats.Caller, r *chatv1.AppendStreamRequest) (*chatv1.AppendStreamResponse, error) {
	appended, err := a.Chats.AppendStream(ctx, caller, r.GetConversationId(), r.GetStreamId(), int(r.GetIndex()), r.GetText())
	if err != nil {
		return nil, err
	}
	return wire.Appended(appended), nil
}

func (a *API) FinishStream(ctx context.Context, caller chats.Caller, r *chatv1.FinishStreamRequest) (*chatv1.FinishStreamResponse, error) {
	m, duplicate, err := a.Chats.FinishStream(ctx, caller, r.GetConversationId(), r.GetStreamId(), int(r.GetNextIndex()))
	if err != nil {
		return nil, err
	}
	if !duplicate {
		a.Metrics.Sent(ctx, kindName(m.Kind), a.Transport)
	}
	return &chatv1.FinishStreamResponse{Message: wire.Message(m), Duplicate: duplicate}, nil
}

func (a *API) AbortStream(ctx context.Context, caller chats.Caller, r *chatv1.AbortStreamRequest) (*chatv1.Stream, error) {
	st, err := a.Chats.AbortStream(ctx, caller, r.GetConversationId(), r.GetStreamId())
	if err != nil {
		return nil, err
	}
	return wire.Stream(st), nil
}

func (a *API) ListStreams(ctx context.Context, caller chats.Caller, r *chatv1.ListStreamsRequest) (*chatv1.ListStreamsResponse, error) {
	list, err := a.Chats.Streams(ctx, caller, r.GetConversationId(), r.GetPageToken())
	if err != nil {
		return nil, err
	}
	res := &chatv1.ListStreamsResponse{Streams: wire.Streams(list)}
	if n := fitting(res.GetStreams(), a.pageBytes()); n < len(list) {
		res.Streams = res.Streams[:n]
		if res.NextPageToken, err = chats.AfterStream(list[n-1]); err != nil {
			return nil, err
		}
	}
	return res, nil
}

func (a *API) GetStream(ctx context.Context, caller chats.Caller, r *chatv1.GetStreamRequest) (*chatv1.Stream, error) {
	st, err := a.Chats.GetStream(ctx, caller, r.GetConversationId(), r.GetStreamId())
	if err != nil {
		return nil, err
	}
	return wire.Stream(st), nil
}

// kindName labels a message kind in metrics.
func kindName(k chat.Kind) string {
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
