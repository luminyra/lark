package rpc

import (
	"context"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/lark/internal/adapter/wire"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
)

// AdminServer implements AdminService for the backends of the apps, which
// call it with their admin keys.
type AdminServer struct {
	chatv1.UnimplementedAdminServiceServer
	Chats *chats.Service
	Auth  Auth
}

var _ chatv1.AdminServiceServer = (*AdminServer)(nil)

func (s *AdminServer) SetDirectAccess(ctx context.Context, r *chatv1.SetDirectAccessRequest) (*chatv1.SetDirectAccessResponse, error) {
	admin, err := s.Auth.Admin(ctx)
	if err != nil {
		return nil, err
	}
	var allowed bool
	switch r.GetDecision() {
	case chatv1.DirectAccessDecision_DIRECT_ACCESS_DECISION_ALLOW:
		allowed = true
	case chatv1.DirectAccessDecision_DIRECT_ACCESS_DECISION_DENY:
	default:
		return nil, chat.Invalid("decision", "decision must be ALLOW or DENY")
	}
	state, applied, err := s.Chats.SetDirectAccess(ctx, admin, r.GetUserId(), r.GetPeerId(), allowed, r.GetRevision())
	if err != nil {
		return nil, err
	}
	return &chatv1.SetDirectAccessResponse{Access: wire.DirectAccess(state), Applied: applied}, nil
}

func (s *AdminServer) GetDirectAccess(ctx context.Context, r *chatv1.GetDirectAccessRequest) (*chatv1.DirectAccess, error) {
	admin, err := s.Auth.Admin(ctx)
	if err != nil {
		return nil, err
	}
	state, err := s.Chats.GetDirectAccess(ctx, admin, r.GetUserId(), r.GetPeerId())
	if err != nil {
		return nil, err
	}
	return wire.DirectAccess(state), nil
}

func (s *AdminServer) AddMembers(ctx context.Context, r *chatv1.AdminServiceAddMembersRequest) (*chatv1.AddMembersResponse, error) {
	admin, err := s.Auth.Admin(ctx)
	if err != nil {
		return nil, err
	}
	added, err := s.Chats.AdminAddMembers(ctx, admin, r.GetConversationId(), r.GetUserIds())
	if err != nil {
		return nil, err
	}
	return &chatv1.AddMembersResponse{AddedIds: added}, nil
}

func (s *AdminServer) CreateGroup(ctx context.Context, r *chatv1.AdminServiceCreateGroupRequest) (*chatv1.AdminServiceCreateGroupResponse, error) {
	admin, err := s.Auth.Admin(ctx)
	if err != nil {
		return nil, err
	}
	c, duplicate, err := s.Chats.AdminCreateGroup(ctx, admin, r.GetOwnerId(), chats.GroupInput{
		Name: r.GetName(), AvatarKey: r.GetAvatarKey(), MemberIDs: r.GetMemberIds(), ClientGroupID: r.GetClientGroupId(),
	}, r.GetAttributes())
	if err != nil {
		return nil, err
	}
	return &chatv1.AdminServiceCreateGroupResponse{Conversation: wire.Conversation(chat.View{Conversation: c}), Duplicate: duplicate}, nil
}

func (s *AdminServer) SetConversationAttributes(ctx context.Context, r *chatv1.SetConversationAttributesRequest) (*chatv1.SetConversationAttributesResponse, error) {
	admin, err := s.Auth.Admin(ctx)
	if err != nil {
		return nil, err
	}
	attributes, seq, err := s.Chats.SetAttributes(ctx, admin, r.GetConversationId(), r.GetSet(), r.GetRemove())
	if err != nil {
		return nil, err
	}
	return &chatv1.SetConversationAttributesResponse{Attributes: attributes, Seq: seq}, nil
}

func (s *AdminServer) GetConversationAttributes(ctx context.Context, r *chatv1.GetConversationAttributesRequest) (*chatv1.GetConversationAttributesResponse, error) {
	admin, err := s.Auth.Admin(ctx)
	if err != nil {
		return nil, err
	}
	attributes, err := s.Chats.Attributes(ctx, admin, r.GetConversationId())
	if err != nil {
		return nil, err
	}
	return &chatv1.GetConversationAttributesResponse{Attributes: attributes}, nil
}
