package rpc

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	adminv1 "github.com/luminyra/lark/api/gen/go/lark/admin/v1"
	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/lark/internal/adapter/wire"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/application/console"
	"github.com/luminyra/lark/internal/application/settings"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/wake"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// ConsoleServer implements lark.admin.v1.AdminService. The middleware has let
// in only operators whose roles allow the method; see Operators. What it
// reads comes from Console, which knows no message; only OpenReportMessages
// shows any.
type ConsoleServer struct {
	adminv1.UnimplementedAdminServiceServer
	Console  *console.Service
	Chats    *chats.Service
	Settings *settings.Service
	Live     InUse
	// MaxPushWait is how long a notification waits for push settings that can
	// be used.
	MaxPushWait time.Duration
	// Defaults are the limits of users in an app that sets none.
	Defaults chats.UserLimits
}

var _ adminv1.AdminServiceServer = (*ConsoleServer)(nil)

// acting returns the operator who made the call, acting in app, which lark
// must serve.
func (s *ConsoleServer) acting(ctx context.Context, app string) (chats.Operator, error) {
	if !s.Console.Apps.Has(app) {
		return chats.Operator{}, chat.ErrAppNotFound
	}
	return chats.Operator{App: app, ID: operatorOf(ctx).ID}, nil
}

func (s *ConsoleServer) GetOperator(ctx context.Context, _ *adminv1.GetOperatorRequest) (*adminv1.Operator, error) {
	op := operatorOf(ctx)
	return &adminv1.Operator{UserId: op.ID, Name: op.Name, Admin: op.Admin, Settings: op.Settings}, nil
}

func (s *ConsoleServer) GetOverview(ctx context.Context, r *adminv1.GetOverviewRequest) (*adminv1.Overview, error) {
	o, err := s.Console.Overview(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	out := &adminv1.Overview{Groups: count(o.Groups), OpenReports: count(o.OpenReports), MessagesCountedUntil: wire.Timestamp(o.CountedUntil)}
	for _, d := range o.Days {
		out.Messages = append(out.Messages, &adminv1.DayCount{Day: d.Day.Format(time.DateOnly), Count: d.Messages})
	}
	return out, nil
}

func (s *ConsoleServer) ListGroups(ctx context.Context, r *adminv1.ListGroupsRequest) (*adminv1.ListGroupsResponse, error) {
	list, next, err := s.Console.Groups(ctx, console.GroupQuery{
		App: r.GetAppId(), NamePrefix: r.GetNamePrefix(), Owner: r.GetOwnerId(), Member: r.GetMemberId(), State: chat.Enum[console.GroupState](r.GetState()),
	}, int(r.GetPageSize()), r.GetPageToken())
	if err != nil {
		return nil, err
	}
	people, err := s.people(ctx, r.GetAppId(), func(add func(string)) {
		for _, c := range list {
			add(c.OwnerID)
		}
	})
	if err != nil {
		return nil, err
	}
	out := &adminv1.ListGroupsResponse{NextPageToken: next}
	for _, c := range list {
		out.Groups = append(out.Groups, group(c, people))
	}
	return out, nil
}

func (s *ConsoleServer) GetGroup(ctx context.Context, r *adminv1.GetGroupRequest) (*adminv1.GroupDetail, error) {
	return s.group(ctx, r.GetAppId(), r.GetConversationId())
}

func (s *ConsoleServer) group(ctx context.Context, app string, id int64) (*adminv1.GroupDetail, error) {
	g, err := s.Console.Group(ctx, app, id)
	if err != nil {
		return nil, err
	}
	people, err := s.people(ctx, app, func(add func(string)) { add(g.Conversation.OwnerID) })
	if err != nil {
		return nil, err
	}
	return &adminv1.GroupDetail{
		Group: group(g.Conversation, people), AvatarKey: g.Conversation.AvatarKey, Attributes: g.Conversation.Attributes,
		SilencedCount: wire.Count(g.Silenced), OpenReports: count(g.OpenReports),
	}, nil
}

func (s *ConsoleServer) ListGroupMembers(ctx context.Context, r *adminv1.ListGroupMembersRequest) (*adminv1.ListGroupMembersResponse, error) {
	list, next, err := s.Console.Members(ctx, r.GetAppId(), r.GetConversationId(), int(r.GetPageSize()), r.GetPageToken())
	if err != nil {
		return nil, err
	}
	people, err := s.people(ctx, r.GetAppId(), func(add func(string)) {
		for _, m := range list {
			add(m.UserID)
		}
	})
	if err != nil {
		return nil, err
	}
	out := &adminv1.ListGroupMembersResponse{NextPageToken: next}
	for _, m := range list {
		out.Members = append(out.Members, member(m, people))
	}
	return out, nil
}

func (s *ConsoleServer) SetGroupSilence(ctx context.Context, r *adminv1.SetGroupSilenceRequest) (*adminv1.GroupDetail, error) {
	op, err := s.acting(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	if err := s.Chats.OperatorSilenceGroup(ctx, op, r.GetConversationId(), r.GetSilenceAll(), r.GetReason()); err != nil {
		return nil, err
	}
	return s.group(ctx, op.App, r.GetConversationId())
}

func (s *ConsoleServer) DisbandGroup(ctx context.Context, r *adminv1.DisbandGroupRequest) (*adminv1.DisbandGroupResponse, error) {
	op, err := s.acting(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	return &adminv1.DisbandGroupResponse{}, s.Chats.OperatorDisband(ctx, op, r.GetConversationId(), r.GetReason())
}

func (s *ConsoleServer) SetMemberSilence(ctx context.Context, r *adminv1.SetMemberSilenceRequest) (*adminv1.GroupMember, error) {
	op, err := s.acting(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	until, err := wire.SilenceUntil(r)
	if err != nil {
		return nil, err
	}
	m, err := s.Chats.OperatorSilenceMember(ctx, op, r.GetConversationId(), r.GetUserId(), until, r.GetReason())
	if err != nil {
		return nil, err
	}
	people, err := s.people(ctx, op.App, func(add func(string)) { add(m.UserID) })
	if err != nil {
		return nil, err
	}
	return member(m, people), nil
}

func (s *ConsoleServer) RemoveGroupMember(ctx context.Context, r *adminv1.RemoveGroupMemberRequest) (*adminv1.RemoveGroupMemberResponse, error) {
	op, err := s.acting(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	return &adminv1.RemoveGroupMemberResponse{}, s.Chats.OperatorRemoveMember(ctx, op, r.GetConversationId(), r.GetUserId(), r.GetReason())
}

func (s *ConsoleServer) ListReports(ctx context.Context, r *adminv1.ListReportsRequest) (*adminv1.ListReportsResponse, error) {
	if r.GetOrder() < adminv1.ReportOrder_REPORT_ORDER_UNSPECIFIED || r.GetOrder() > adminv1.ReportOrder_REPORT_ORDER_OLDEST_FIRST {
		return nil, chat.Invalid("order", "order is unknown")
	}
	list, next, err := s.Console.Reports(ctx, console.ReportQuery{
		App: r.GetAppId(), State: chat.Enum[chat.ReportState](r.GetState()), Kind: r.GetKind(), Reported: r.GetReportedUserId(), Reporter: r.GetReporterId(),
		Conversation: r.GetConversationId(), OldestFirst: r.GetOrder() == adminv1.ReportOrder_REPORT_ORDER_OLDEST_FIRST,
	}, int(r.GetPageSize()), r.GetPageToken())
	if err != nil {
		return nil, err
	}
	out := &adminv1.ListReportsResponse{NextPageToken: next}
	out.Reports, err = s.reports(ctx, r.GetAppId(), list...)
	return out, err
}

func (s *ConsoleServer) GetReport(ctx context.Context, r *adminv1.GetReportRequest) (*adminv1.Report, error) {
	return s.report(ctx, r.GetAppId(), r.GetReportId())
}

func (s *ConsoleServer) report(ctx context.Context, app string, id int64) (*adminv1.Report, error) {
	r, err := s.Console.Report(ctx, app, id)
	if err != nil {
		return nil, err
	}
	list, err := s.reports(ctx, app, r)
	if err != nil {
		return nil, err
	}
	return list[0], nil
}

func (s *ConsoleServer) OpenReportMessages(ctx context.Context, r *adminv1.OpenReportMessagesRequest) (*adminv1.OpenReportMessagesResponse, error) {
	op, err := s.acting(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	opened, err := s.Chats.OpenReport(ctx, op, r.GetReportId())
	if err != nil {
		return nil, err
	}
	people, err := s.people(ctx, op.App, func(add func(string)) {
		for _, m := range opened.Messages {
			add(m.Message.SenderID)
		}
	})
	if err != nil {
		return nil, err
	}
	out := &adminv1.OpenReportMessagesResponse{Note: opened.Note}
	for _, m := range opened.Messages {
		pb := wire.Message(m.Message)
		out.Messages = append(out.Messages, &adminv1.ReportedMessage{
			Seq: pb.GetSeq(), MessageId: pb.GetMessageId(), Sender: people.of(m.Message.SenderID), Kind: pb.GetKind(), Text: pb.GetText(),
			Attachment: pb.GetAttachment(), AttachmentUrl: m.AttachmentURL, ThumbnailUrl: m.ThumbnailURL, UrlExpireTime: wire.Timestamp(m.URLExpires),
			Custom: pb.GetCustom(), Mentions: pb.GetMentions(), MentionAll: pb.GetMentionAll(),
			CreateTime: pb.GetCreateTime(), EditTime: pb.GetEditTime(), Recalled: pb.GetRecalled(),
		})
	}
	return out, nil
}

func (s *ConsoleServer) RecallReportedMessage(ctx context.Context, r *adminv1.RecallReportedMessageRequest) (*adminv1.Report, error) {
	op, err := s.acting(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	if err := s.Chats.RecallReported(ctx, op, r.GetReportId(), r.GetSeq(), r.GetReason()); err != nil {
		return nil, err
	}
	return s.report(ctx, op.App, r.GetReportId())
}

func (s *ConsoleServer) SettleReport(ctx context.Context, r *adminv1.SettleReportRequest) (*adminv1.Report, error) {
	op, err := s.acting(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	until, err := at("silence_until", r.GetSilenceUntil())
	if err != nil {
		return nil, err
	}
	if err := s.Chats.SettleReport(ctx, op, r.GetReportId(), r.GetReason(), chats.Settlement{
		Dismiss: r.GetDismiss(), Recall: r.GetRecall(), Silence: r.GetSilenceUserIds(), Until: until,
	}); err != nil {
		return nil, err
	}
	return s.report(ctx, op.App, r.GetReportId())
}

func (s *ConsoleServer) GetUser(ctx context.Context, r *adminv1.GetUserRequest) (*adminv1.User, error) {
	u, err := s.Console.User(ctx, r.GetAppId(), r.GetUserId())
	if err != nil {
		return nil, err
	}
	out := &adminv1.User{
		User: &adminv1.Person{UserId: u.ID, Name: u.Name}, Groups: count(u.Groups), DirectConversations: count(u.Direct),
		ReportsAgainst: count(u.Against), OpenReportsAgainst: count(u.OpenAgainst), ReportsMade: count(u.ReportsMade),
	}
	for _, x := range u.Silences {
		out.Silences = append(out.Silences, &adminv1.Silence{
			ConversationId: x.Conversation.ID, GroupName: x.Conversation.Name, Until: wire.Timestamp(x.Member.SilencedUntil),
		})
	}
	return out, nil
}

func (s *ConsoleServer) ListUserGroups(ctx context.Context, r *adminv1.ListUserGroupsRequest) (*adminv1.ListUserGroupsResponse, error) {
	list, next, err := s.Console.UserGroups(ctx, r.GetAppId(), r.GetUserId(), int(r.GetPageSize()), r.GetPageToken())
	if err != nil {
		return nil, err
	}
	people, err := s.people(ctx, r.GetAppId(), func(add func(string)) {
		for _, x := range list {
			add(x.Conversation.OwnerID)
		}
	})
	if err != nil {
		return nil, err
	}
	out := &adminv1.ListUserGroupsResponse{NextPageToken: next}
	for _, x := range list {
		m := member(x.Member, people)
		out.Groups = append(out.Groups, &adminv1.UserGroup{Group: group(x.Conversation, people), Role: m.GetRole(), JoinTime: m.GetJoinTime(), SilenceUntil: m.GetSilenceUntil()})
	}
	return out, nil
}

func (s *ConsoleServer) ListAuditEvents(ctx context.Context, r *adminv1.ListAuditEventsRequest) (*adminv1.ListAuditEventsResponse, error) {
	q := wake.Query{
		Stream: r.GetAppId(), ActorID: strings.TrimSpace(r.GetActorId()), Action: r.GetAction(), ResourceType: r.GetResourceType(),
		ResourceID: strings.TrimSpace(r.GetResourceId()), Limit: int(r.GetPageSize()), Cursor: r.GetPageToken(),
	}
	for field, value := range map[string]string{"actor_id": q.ActorID, "action": q.Action, "resource_type": q.ResourceType, "resource_id": q.ResourceID} {
		if strings.ContainsRune(value, 0) {
			return nil, chat.Invalid(field, field+" must not hold NUL characters")
		}
	}
	var err error
	if q.Since, err = at("since", r.GetSince()); err != nil {
		return nil, err
	}
	if q.Until, err = at("until", r.GetUntil()); err != nil {
		return nil, err
	}
	page, err := s.Console.AuditEvents(ctx, q)
	if err != nil {
		return nil, err
	}
	out := &adminv1.ListAuditEventsResponse{NextPageToken: page.Next}
	for _, e := range page.Events {
		event := &adminv1.AuditEvent{
			Id: e.ID, AppId: e.Stream, Time: wire.Timestamp(e.OccurredAt), ActorId: e.Actor.ID, Action: e.Action,
			ResourceType: e.Resource.Type, ResourceId: e.Resource.ID, Reason: e.Reason, Attributes: map[string]string{}, ClientIp: e.Client.IP,
		}
		for k, v := range e.Attrs {
			switch v := v.(type) {
			case string:
				event.Attributes[k] = v
			case json.Number:
				event.Attributes[k] = v.String()
			default:
				event.Attributes[k] = fmt.Sprint(v)
			}
		}
		out.Events = append(out.Events, event)
	}
	return out, nil
}

// at returns the time of a request's field, zero when it is not set.
func at(field string, t *timestamppb.Timestamp) (time.Time, error) {
	if t == nil {
		return time.Time{}, nil
	}
	if !t.IsValid() {
		return time.Time{}, chat.Invalid(field, field+" is not a valid time")
	}
	return t.AsTime(), nil
}

// people are the names of the users that a response names.
type people map[string]string

// people reads the names of the users of app that each adds.
func (s *ConsoleServer) people(ctx context.Context, app string, each func(add func(string))) (people, error) {
	var ids []string
	each(func(id string) { ids = append(ids, id) })
	return s.Console.Names(ctx, app, ids)
}

// of returns a user, or nil for one whom ward deleted.
func (p people) of(id string) *adminv1.Person {
	if id == "" {
		return nil
	}
	return &adminv1.Person{UserId: id, Name: p[id]}
}

func count(c console.Count) *adminv1.Count {
	return &adminv1.Count{Value: wire.Count(c.Value), More: c.More}
}

func group(c chat.Conversation, p people) *adminv1.Group {
	state := adminv1.GroupState_GROUP_STATE_OPEN
	if c.SilenceAll {
		state = adminv1.GroupState_GROUP_STATE_SILENCED
	}
	return &adminv1.Group{
		ConversationId: c.ID, AppId: c.App, Name: c.Name, Owner: p.of(c.OwnerID), MemberCount: wire.Count(c.MemberCount), MessageCount: c.MsgCount,
		State: state, CreateTime: wire.Timestamp(c.CreatedAt), UpdateTime: wire.Timestamp(c.UpdatedAt),
	}
}

// member converts a member, leaving out a silence that has passed.
func member(m chat.Membership, p people) *adminv1.GroupMember {
	pb := &adminv1.GroupMember{User: p.of(m.UserID), Role: chatv1.Role(m.Role), JoinTime: wire.Timestamp(m.JoinedAt)}
	if m.SilencedUntil.After(time.Now()) {
		pb.SilenceUntil = wire.Timestamp(m.SilencedUntil)
	}
	return pb
}

// reports converts reports of app.
func (s *ConsoleServer) reports(ctx context.Context, app string, list ...chat.Report) ([]*adminv1.Report, error) {
	people, err := s.people(ctx, app, func(add func(string)) {
		for _, r := range list {
			add(r.ReporterID)
			for _, u := range r.Reported {
				add(u.UserID)
			}
		}
	})
	if err != nil {
		return nil, err
	}
	out := make([]*adminv1.Report, len(list))
	for i, r := range list {
		readable, until := s.Console.Readable(r)
		pb := &adminv1.Report{
			ReportId: r.ID, AppId: r.App, ConversationId: r.ConversationID, ConversationType: chatv1.ConversationType(r.ConversationType),
			GroupName: r.ConversationName, Reporter: people.of(r.ReporterID), Kind: r.Kind, Seqs: r.Seqs, State: adminv1.ReportState(r.State),
			CreateTime: wire.Timestamp(r.CreatedAt), SettleTime: wire.Timestamp(r.SettledAt), SettledBy: r.SettledBy, SettleReason: r.SettleReason,
			RecalledCount: wire.Count(r.Recalled), MessagesAvailable: readable, MessagesExpireTime: wire.Timestamp(until),
		}
		for _, u := range r.Reported {
			pb.ReportedUsers = append(pb.ReportedUsers, &adminv1.ReportedUser{User: people.of(u.UserID), SilenceUntil: wire.Timestamp(u.SilencedUntil)})
		}
		out[i] = pb
	}
	return out, nil
}
