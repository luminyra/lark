//go:build integration

package chats_test

import (
	"context"
	"time"

	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
)

// faultyStore fails the call that its injector picks.
type faultyStore struct {
	next chats.Store
	f    *injector
}

func (s faultyStore) Tx(ctx context.Context, fn func(ctx context.Context) error) error {
	if err := s.f.fail(); err != nil {
		return err
	}
	return s.next.Tx(ctx, fn)
}

func (s faultyStore) Now(ctx context.Context) (time.Time, error) {
	if err := s.f.fail(); err != nil {
		return time.Time{}, err
	}
	return s.next.Now(ctx)
}

func (s faultyStore) LockConversation(ctx context.Context, app string, id int64) (chat.Conversation, error) {
	if err := s.f.fail(); err != nil {
		return chat.Conversation{}, err
	}
	return s.next.LockConversation(ctx, app, id)
}

func (s faultyStore) Conversation(ctx context.Context, app string, id int64) (chat.Conversation, error) {
	if err := s.f.fail(); err != nil {
		return chat.Conversation{}, err
	}
	return s.next.Conversation(ctx, app, id)
}

func (s faultyStore) CreateDirect(ctx context.Context, c chat.Conversation) (chat.Conversation, bool, error) {
	if err := s.f.fail(); err != nil {
		return chat.Conversation{}, false, err
	}
	return s.next.CreateDirect(ctx, c)
}

func (s faultyStore) InsertConversation(ctx context.Context, c chat.Conversation) error {
	if err := s.f.fail(); err != nil {
		return err
	}
	return s.next.InsertConversation(ctx, c)
}

func (s faultyStore) UpdateConversation(ctx context.Context, c chat.Conversation, touch bool) error {
	if err := s.f.fail(); err != nil {
		return err
	}
	return s.next.UpdateConversation(ctx, c, touch)
}

func (s faultyStore) DeleteConversation(ctx context.Context, id int64) error {
	if err := s.f.fail(); err != nil {
		return err
	}
	return s.next.DeleteConversation(ctx, id)
}

func (s faultyStore) Member(ctx context.Context, conversation int64, user string) (chat.Membership, error) {
	if err := s.f.fail(); err != nil {
		return chat.Membership{}, err
	}
	return s.next.Member(ctx, conversation, user)
}

func (s faultyStore) Members(ctx context.Context, conversation int64) ([]chat.Membership, error) {
	if err := s.f.fail(); err != nil {
		return nil, err
	}
	return s.next.Members(ctx, conversation)
}

func (s faultyStore) MemberPage(ctx context.Context, conversation int64, after chats.MemberPosition, limit int) ([]chat.Membership, error) {
	if err := s.f.fail(); err != nil {
		return nil, err
	}
	return s.next.MemberPage(ctx, conversation, after, limit)
}

func (s faultyStore) InsertMembers(ctx context.Context, members []chat.Membership) error {
	if err := s.f.fail(); err != nil {
		return err
	}
	return s.next.InsertMembers(ctx, members)
}

func (s faultyStore) UpdateMember(ctx context.Context, m chat.Membership) error {
	if err := s.f.fail(); err != nil {
		return err
	}
	return s.next.UpdateMember(ctx, m)
}

func (s faultyStore) MoveRead(ctx context.Context, conversation int64, user string, seq, count int64) (bool, error) {
	if err := s.f.fail(); err != nil {
		return false, err
	}
	return s.next.MoveRead(ctx, conversation, user, seq, count)
}

func (s faultyStore) DeleteMember(ctx context.Context, conversation int64, user string) error {
	if err := s.f.fail(); err != nil {
		return err
	}
	return s.next.DeleteMember(ctx, conversation, user)
}

func (s faultyStore) Unhide(ctx context.Context, conversation int64) error {
	if err := s.f.fail(); err != nil {
		return err
	}
	return s.next.Unhide(ctx, conversation)
}

func (s faultyStore) Views(ctx context.Context, app, user string, order chats.ListOrder, filter *chats.AttributeFilter, after *chats.ViewPosition, limit int) ([]chat.View, error) {
	if err := s.f.fail(); err != nil {
		return nil, err
	}
	return s.next.Views(ctx, app, user, order, filter, after, limit)
}

func (s faultyStore) ConversationIDs(ctx context.Context, app, user string) ([]int64, error) {
	if err := s.f.fail(); err != nil {
		return nil, err
	}
	return s.next.ConversationIDs(ctx, app, user)
}

func (s faultyStore) Badge(ctx context.Context, app, user string) (int64, error) {
	if err := s.f.fail(); err != nil {
		return 0, err
	}
	return s.next.Badge(ctx, app, user)
}

func (s faultyStore) InsertMessage(ctx context.Context, m chat.Message) error {
	if err := s.f.fail(); err != nil {
		return err
	}
	return s.next.InsertMessage(ctx, m)
}

func (s faultyStore) Message(ctx context.Context, conversation, seq int64) (chat.Message, error) {
	if err := s.f.fail(); err != nil {
		return chat.Message{}, err
	}
	return s.next.Message(ctx, conversation, seq)
}

func (s faultyStore) MessageByClientID(ctx context.Context, conversation int64, sender, clientID string) (chat.Message, error) {
	if err := s.f.fail(); err != nil {
		return chat.Message{}, err
	}
	return s.next.MessageByClientID(ctx, conversation, sender, clientID)
}

func (s faultyStore) AdmitUpload(ctx context.Context, app, user string, size int64, quota chats.UploadQuota, now time.Time) error {
	if err := s.f.fail(); err != nil {
		return err
	}
	return s.next.AdmitUpload(ctx, app, user, size, quota, now)
}

func (s faultyStore) DeleteUploadQuotasBefore(ctx context.Context, t time.Time) (int64, error) {
	if err := s.f.fail(); err != nil {
		return 0, err
	}
	return s.next.DeleteUploadQuotasBefore(ctx, t)
}

func (s faultyStore) ClaimUpload(ctx context.Context, key string, d time.Duration) (bool, error) {
	if err := s.f.fail(); err != nil {
		return false, err
	}
	return s.next.ClaimUpload(ctx, key, d)
}

func (s faultyStore) ReleaseUpload(ctx context.Context, key string) error {
	if err := s.f.fail(); err != nil {
		return err
	}
	return s.next.ReleaseUpload(ctx, key)
}

func (s faultyStore) DeleteUploadClaims(ctx context.Context) error {
	if err := s.f.fail(); err != nil {
		return err
	}
	return s.next.DeleteUploadClaims(ctx)
}

func (s faultyStore) AttachmentType(ctx context.Context, conversation, floor int64, key string) (string, error) {
	if err := s.f.fail(); err != nil {
		return "", err
	}
	return s.next.AttachmentType(ctx, conversation, floor, key)
}

func (s faultyStore) UpdateMessage(ctx context.Context, m chat.Message) error {
	if err := s.f.fail(); err != nil {
		return err
	}
	return s.next.UpdateMessage(ctx, m)
}

func (s faultyStore) Messages(ctx context.Context, conversation, from, floor int64, limit int, backward bool) ([]chat.Message, error) {
	if err := s.f.fail(); err != nil {
		return nil, err
	}
	return s.next.Messages(ctx, conversation, from, floor, limit, backward)
}

func (s faultyStore) CountAt(ctx context.Context, conversation, seq int64) (int64, error) {
	if err := s.f.fail(); err != nil {
		return 0, err
	}
	return s.next.CountAt(ctx, conversation, seq)
}

func (s faultyStore) Anonymize(ctx context.Context, conversation int64, user string) error {
	if err := s.f.fail(); err != nil {
		return err
	}
	return s.next.Anonymize(ctx, conversation, user)
}

func (s faultyStore) NextChanges(ctx context.Context, app, user string, n int) (int64, error) {
	if err := s.f.fail(); err != nil {
		return 0, err
	}
	return s.next.NextChanges(ctx, app, user, n)
}

func (s faultyStore) NextSeq(ctx context.Context, conversation int64) (int64, error) {
	if err := s.f.fail(); err != nil {
		return 0, err
	}
	return s.next.NextSeq(ctx, conversation)
}

func (s faultyStore) InsertChanges(ctx context.Context, changes []chat.Change) error {
	if err := s.f.fail(); err != nil {
		return err
	}
	return s.next.InsertChanges(ctx, changes)
}

func (s faultyStore) Changes(ctx context.Context, app, user string, after int64, limit int) ([]chat.Change, error) {
	if err := s.f.fail(); err != nil {
		return nil, err
	}
	return s.next.Changes(ctx, app, user, after, limit)
}

func (s faultyStore) LastChange(ctx context.Context, app, user string) (int64, error) {
	if err := s.f.fail(); err != nil {
		return 0, err
	}
	return s.next.LastChange(ctx, app, user)
}

func (s faultyStore) Activity(ctx context.Context, app, user string, since, until time.Time, after *chats.ViewPosition, limit int) ([]chat.Conversation, error) {
	if err := s.f.fail(); err != nil {
		return nil, err
	}
	return s.next.Activity(ctx, app, user, since, until, after, limit)
}

func (s faultyStore) DeleteChangesBefore(ctx context.Context, t time.Time) (int64, error) {
	if err := s.f.fail(); err != nil {
		return 0, err
	}
	return s.next.DeleteChangesBefore(ctx, t)
}

func (s faultyStore) PutUser(ctx context.Context, app, user, name string, at time.Time) error {
	if err := s.f.fail(); err != nil {
		return err
	}
	return s.next.PutUser(ctx, app, user, name, at)
}

func (s faultyStore) UserName(ctx context.Context, app, user string) (string, error) {
	if err := s.f.fail(); err != nil {
		return "", err
	}
	return s.next.UserName(ctx, app, user)
}

func (s faultyStore) NotificationSettings(ctx context.Context, app string, users []string) (map[string]chat.NotificationSettings, error) {
	if err := s.f.fail(); err != nil {
		return nil, err
	}
	return s.next.NotificationSettings(ctx, app, users)
}

func (s faultyStore) PutNotificationSettings(ctx context.Context, app, user string, settings chat.NotificationSettings) error {
	if err := s.f.fail(); err != nil {
		return err
	}
	return s.next.PutNotificationSettings(ctx, app, user, settings)
}

func (s faultyStore) DeleteUser(ctx context.Context, app, user string, at time.Time) error {
	if err := s.f.fail(); err != nil {
		return err
	}
	return s.next.DeleteUser(ctx, app, user, at)
}

func (s faultyStore) DeleteUserMarksBefore(ctx context.Context, t time.Time) (int64, error) {
	if err := s.f.fail(); err != nil {
		return 0, err
	}
	return s.next.DeleteUserMarksBefore(ctx, t)
}

func (s faultyStore) LockPair(ctx context.Context, app, key string) (*chat.DirectAccess, error) {
	if err := s.f.fail(); err != nil {
		return nil, err
	}
	return s.next.LockPair(ctx, app, key)
}

func (s faultyStore) DirectAccess(ctx context.Context, app, key string) (*chat.DirectAccess, error) {
	if err := s.f.fail(); err != nil {
		return nil, err
	}
	return s.next.DirectAccess(ctx, app, key)
}

func (s faultyStore) PutDirectAccess(ctx context.Context, a chat.DirectAccess) (chat.DirectAccess, error) {
	if err := s.f.fail(); err != nil {
		return chat.DirectAccess{}, err
	}
	return s.next.PutDirectAccess(ctx, a)
}

func (s faultyStore) Managers(ctx context.Context, conversation int64) ([]chat.Membership, error) {
	if err := s.f.fail(); err != nil {
		return nil, err
	}
	return s.next.Managers(ctx, conversation)
}

func (s faultyStore) CountMembers(ctx context.Context, conversation int64, users []string) (int, error) {
	if err := s.f.fail(); err != nil {
		return 0, err
	}
	return s.next.CountMembers(ctx, conversation, users)
}

func (s faultyStore) MoveCleared(ctx context.Context, conversation int64, user string, through int64) (bool, error) {
	if err := s.f.fail(); err != nil {
		return false, err
	}
	return s.next.MoveCleared(ctx, conversation, user, through)
}

func (s faultyStore) Summaries(ctx context.Context, views []chat.View) ([]chat.Summary, error) {
	if err := s.f.fail(); err != nil {
		return nil, err
	}
	return s.next.Summaries(ctx, views)
}

func (s faultyStore) SetPinned(ctx context.Context, conversation int64, user string, pinned bool) (time.Time, bool, error) {
	if err := s.f.fail(); err != nil {
		return time.Time{}, false, err
	}
	return s.next.SetPinned(ctx, conversation, user, pinned)
}

func (s faultyStore) SetSilence(ctx context.Context, conversation int64, user string, until time.Time) error {
	if err := s.f.fail(); err != nil {
		return err
	}
	return s.next.SetSilence(ctx, conversation, user, until)
}

func (s faultyStore) InsertStream(ctx context.Context, st chat.Stream) (bool, error) {
	if err := s.f.fail(); err != nil {
		return false, err
	}
	return s.next.InsertStream(ctx, st)
}

func (s faultyStore) LockStream(ctx context.Context, conversation, id int64) (chat.Stream, error) {
	if err := s.f.fail(); err != nil {
		return chat.Stream{}, err
	}
	return s.next.LockStream(ctx, conversation, id)
}

func (s faultyStore) Stream(ctx context.Context, conversation, id int64) (chat.Stream, error) {
	if err := s.f.fail(); err != nil {
		return chat.Stream{}, err
	}
	return s.next.Stream(ctx, conversation, id)
}

func (s faultyStore) StreamByClientID(ctx context.Context, conversation int64, sender, clientID string) (chat.Stream, error) {
	if err := s.f.fail(); err != nil {
		return chat.Stream{}, err
	}
	return s.next.StreamByClientID(ctx, conversation, sender, clientID)
}

func (s faultyStore) UpdateStream(ctx context.Context, st chat.Stream) error {
	if err := s.f.fail(); err != nil {
		return err
	}
	return s.next.UpdateStream(ctx, st)
}

func (s faultyStore) LiveStreams(ctx context.Context, conversation int64, sender string, now time.Time) ([]chat.Stream, error) {
	if err := s.f.fail(); err != nil {
		return nil, err
	}
	return s.next.LiveStreams(ctx, conversation, sender, now)
}

func (s faultyStore) IdleStreams(ctx context.Context, now time.Time, limit int) ([]chat.Stream, error) {
	if err := s.f.fail(); err != nil {
		return nil, err
	}
	return s.next.IdleStreams(ctx, now, limit)
}

func (s faultyStore) DeleteStreamsBefore(ctx context.Context, t time.Time) (int64, error) {
	if err := s.f.fail(); err != nil {
		return 0, err
	}
	return s.next.DeleteStreamsBefore(ctx, t)
}

func (s faultyStore) SearchMessages(ctx context.Context, app, user string, f chats.MessageFilter, limit int) ([]chat.Message, error) {
	if err := s.f.fail(); err != nil {
		return nil, err
	}
	return s.next.SearchMessages(ctx, app, user, f, limit)
}

func (s faultyStore) IndexMessages(ctx context.Context, limit int) (int, error) {
	if err := s.f.fail(); err != nil {
		return 0, err
	}
	return s.next.IndexMessages(ctx, limit)
}

func (s faultyStore) InsertReaction(ctx context.Context, r chat.Reaction) error {
	if err := s.f.fail(); err != nil {
		return err
	}
	return s.next.InsertReaction(ctx, r)
}

func (s faultyStore) DeleteReaction(ctx context.Context, conversation, seq int64, user, emoji string) error {
	if err := s.f.fail(); err != nil {
		return err
	}
	return s.next.DeleteReaction(ctx, conversation, seq, user, emoji)
}

func (s faultyStore) ReactionCounts(ctx context.Context, user string, messages []chat.Message) ([][]chat.ReactionCount, error) {
	if err := s.f.fail(); err != nil {
		return nil, err
	}
	return s.next.ReactionCounts(ctx, user, messages)
}

func (s faultyStore) Reactions(ctx context.Context, conversation, seq int64, emoji string, after int64, limit int) ([]chat.Reaction, error) {
	if err := s.f.fail(); err != nil {
		return nil, err
	}
	return s.next.Reactions(ctx, conversation, seq, emoji, after, limit)
}

func (s faultyStore) ClaimGroup(ctx context.Context, app, creator, clientID string, id int64) (chat.GroupClaim, error) {
	if err := s.f.fail(); err != nil {
		return chat.GroupClaim{}, err
	}
	return s.next.ClaimGroup(ctx, app, creator, clientID, id)
}

func (s faultyStore) DeleteGroupClaimsBefore(ctx context.Context, t time.Time) (int64, error) {
	if err := s.f.fail(); err != nil {
		return 0, err
	}
	return s.next.DeleteGroupClaimsBefore(ctx, t)
}

func (s faultyStore) SetMarkedUnread(ctx context.Context, conversation int64, user string, marked bool) (bool, error) {
	if err := s.f.fail(); err != nil {
		return false, err
	}
	return s.next.SetMarkedUnread(ctx, conversation, user, marked)
}

func (s faultyStore) MessagesAt(ctx context.Context, conversation int64, seqs []int64) ([]chat.Message, error) {
	if err := s.f.fail(); err != nil {
		return nil, err
	}
	return s.next.MessagesAt(ctx, conversation, seqs)
}

func (s faultyStore) InsertReport(ctx context.Context, r chat.Report, messages []chat.Message) (int64, error) {
	if err := s.f.fail(); err != nil {
		return 0, err
	}
	return s.next.InsertReport(ctx, r, messages)
}

func (s faultyStore) Report(ctx context.Context, app string, id int64) (chat.Report, error) {
	if err := s.f.fail(); err != nil {
		return chat.Report{}, err
	}
	return s.next.Report(ctx, app, id)
}

func (s faultyStore) LockReport(ctx context.Context, app string, id int64) (chat.Report, error) {
	if err := s.f.fail(); err != nil {
		return chat.Report{}, err
	}
	return s.next.LockReport(ctx, app, id)
}

func (s faultyStore) ReportCopies(ctx context.Context, id int64) ([]chat.Message, error) {
	if err := s.f.fail(); err != nil {
		return nil, err
	}
	return s.next.ReportCopies(ctx, id)
}

func (s faultyStore) UpdateReport(ctx context.Context, r chat.Report) error {
	if err := s.f.fail(); err != nil {
		return err
	}
	return s.next.UpdateReport(ctx, r)
}

func (s faultyStore) ForgetReports(ctx context.Context, app, user string) error {
	if err := s.f.fail(); err != nil {
		return err
	}
	return s.next.ForgetReports(ctx, app, user)
}

func (s faultyStore) DeleteReportCopiesBefore(ctx context.Context, app string, t time.Time) (int64, error) {
	if err := s.f.fail(); err != nil {
		return 0, err
	}
	return s.next.DeleteReportCopiesBefore(ctx, app, t)
}
