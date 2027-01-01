// Package wire converts between lark's domain types and the protobuf
// messages of lark.chat.v1, which both the HTTP API and the socket commands
// carry.
package wire

import (
	"cmp"
	"math"
	"time"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Timestamp converts a time, the zero time to nil.
func Timestamp(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}

// count32 converts a count to the int32 of the API, kept within its range.
func count32(n int) int32 {
	switch {
	case n < 0:
		return 0
	case n > math.MaxInt32:
		return math.MaxInt32
	}
	return int32(n)
}

// Count converts a count, kept within the API's int32.
func Count(n int) int32 { return count32(n) }

// Conversation returns a conversation as the member of v sees it.
func Conversation(v chat.View) *chatv1.Conversation {
	pb := conversation(v.Conversation)
	m := v.Member
	if m.UserID != "" {
		pb.PeerId = v.Conversation.Peer(m.UserID)
		pb.Membership = &chatv1.Membership{
			Role: chatv1.Role(m.Role), ReadSeq: m.ReadSeq, UnreadCount: m.Unread(v.Conversation), Muted: m.Muted,
			JoinSeq: m.JoinSeq, Hidden: m.Hidden, JoinTime: Timestamp(m.JoinedAt), SilenceUntil: Timestamp(m.SilencedUntil),
			ClearedThrough: m.ClearedThrough, PinTime: Timestamp(m.PinnedAt), MarkedUnread: m.MarkedUnread,
		}
	}
	if v.Summary != nil {
		pb.Summary = &chatv1.ConversationSummary{
			UnreadMentionCount: v.Summary.Mentions, FirstUnreadMentionSeq: v.Summary.FirstMention,
		}
		if v.Summary.Last != nil {
			pb.Summary.LastMessage = Preview(*v.Summary.Last)
		}
	}
	return pb
}

// previewRunes bounds the text of a MessagePreview.
const previewRunes = 200

// Preview converts a message to the line a list shows of it, without its
// attachment's key or custom data.
func Preview(m chat.Message) *chatv1.MessagePreview {
	text := m.Content.Text
	switch {
	case m.Content.Attachment != nil:
		text = cmp.Or(m.Content.Attachment.Caption, m.Content.Attachment.Name)
	case m.Content.Custom != nil:
		text = m.Content.Custom.FallbackText
	}
	if r := []rune(text); len(r) > previewRunes {
		text = string(r[:previewRunes])
	}
	return &chatv1.MessagePreview{
		Seq: m.Seq, SenderId: m.SenderID, Kind: chatv1.MessageKind(m.Kind), Text: text,
		CreateTime: Timestamp(m.CreatedAt), Edited: !m.EditedAt.IsZero(),
	}
}

func conversation(c chat.Conversation) *chatv1.Conversation {
	return &chatv1.Conversation{
		ConversationId: c.ID, Type: chatv1.ConversationType(c.Type), Name: c.Name, AvatarKey: c.AvatarKey,
		OwnerId: c.OwnerID, MaxSeq: c.MaxSeq, MemberCount: count32(c.MemberCount),
		CreateTime: Timestamp(c.CreatedAt), UpdateTime: Timestamp(c.UpdatedAt), SilenceAll: c.SilenceAll,
		Attributes: c.Attributes,
	}
}

// Rules converts the rules of an app for its users.
func Rules(r chats.UserRules) *chatv1.Rules {
	return &chatv1.Rules{
		EditWindowSeconds: int64(r.EditWindow / time.Second), RecallWindowSeconds: int64(r.RecallWindow / time.Second),
		ModeratorsRecall: r.ModeratorsRecall, MembersCanMentionAll: r.Groups.MembersCanMentionAll,
		MembersCanAdd: r.Groups.MembersCanAdd && !r.AdminAdditions, MaxGroupMembers: count32(r.Groups.MaxMembers),
		StrictMentions: r.StrictMentions, MaxTextBytes: count32(r.MaxTextBytes), MaxMentions: count32(r.MaxMentions),
		MaxImageBytes: r.Uploads[chat.Image].MaxSize, MaxFileBytes: r.Uploads[chat.File].MaxSize,
		MaxAudioBytes: r.Uploads[chat.Audio].MaxSize, MaxVideoBytes: r.Uploads[chat.Video].MaxSize,
	}
}

// NotificationSettings converts a user's settings of push notifications.
func NotificationSettings(s chat.NotificationSettings) *chatv1.NotificationSettings {
	return &chatv1.NotificationSettings{
		Level: chatv1.NotificationLevel(s.Level), Preview: chatv1.NotificationPreview(s.Preview),
		Silent: s.Silent, MuteMachines: s.MuteMachines, Language: s.Language,
	}
}

// NotificationSettingsInput converts those of a request.
func NotificationSettingsInput(s *chatv1.NotificationSettings) chat.NotificationSettings {
	return chat.NotificationSettings{
		Level: known[chat.NotificationLevel](s.GetLevel()), Preview: known[chat.NotificationPreview](s.GetPreview()),
		Silent: s.GetSilent(), MuteMachines: s.GetMuteMachines(), Language: s.GetLanguage(),
	}
}

// known is chat.Enum for an enum whose 0 is a default: a number out of range
// is -1, for validation to refuse, and not the default.
func known[E ~int8, N ~int32](n N) E {
	if e := chat.Enum[E](n); e != 0 || n == 0 {
		return e
	}
	return -1
}

// Conversations converts views.
func Conversations(views []chat.View) []*chatv1.Conversation {
	out := make([]*chatv1.Conversation, len(views))
	for i, v := range views {
		out[i] = Conversation(v)
	}
	return out
}

// Activity returns a conversation as a sync reports it.
func Activity(c chat.Conversation) *chatv1.ConversationActivity {
	return &chatv1.ConversationActivity{
		ConversationId: c.ID, MaxSeq: c.MaxSeq, Type: chatv1.ConversationType(c.Type), Name: c.Name,
		AvatarKey: c.AvatarKey, OwnerId: c.OwnerID, MemberCount: count32(c.MemberCount), UpdateTime: Timestamp(c.UpdatedAt),
		SilenceAll: c.SilenceAll, Attributes: c.Attributes,
	}
}

// Member returns a member as a member list shows them.
func Member(m chat.Membership) *chatv1.Member {
	return &chatv1.Member{UserId: m.UserID, Role: chatv1.Role(m.Role), JoinTime: Timestamp(m.JoinedAt), SilenceUntil: Timestamp(m.SilencedUntil)}
}

// Members converts memberships.
func Members(ms []chat.Membership) []*chatv1.Member {
	out := make([]*chatv1.Member, len(ms))
	for i, m := range ms {
		out[i] = Member(m)
	}
	return out
}

// Message converts a message.
func Message(m chat.Message) *chatv1.Message {
	pb := &chatv1.Message{
		MessageId: m.ID, ConversationId: m.ConversationID, Seq: m.Seq, SenderId: m.SenderID,
		Kind: chatv1.MessageKind(m.Kind), ClientMsgId: m.ClientMsgID, Text: m.Content.Text,
		TargetSeq: m.TargetSeq, CreateTime: Timestamp(m.CreatedAt), EditTime: Timestamp(m.EditedAt), Recalled: m.Recalled,
		Mentions: m.Content.Mentions, MentionAll: m.Content.MentionAll, ReplyToSeq: m.ReplyToSeq, StreamId: m.StreamID,
	}
	if a := m.Content.Attachment; a != nil {
		pb.Attachment = &chatv1.Attachment{
			Key: a.Key, ContentType: a.ContentType, Size: a.Size, Name: a.Name, Width: a.Width, Height: a.Height,
			DurationMs: a.DurationMS, ThumbnailKey: a.ThumbnailKey, Caption: a.Caption,
		}
	}
	if c := m.Content.Custom; c != nil {
		pb.Custom = &chatv1.Custom{Type: c.Type, Data: c.Data, FallbackText: c.FallbackText}
	}
	if e := m.Content.System; e != nil {
		pb.System = &chatv1.SystemEvent{
			Type: chatv1.SystemEventType(e.Type), ActorId: e.ActorID, UserIds: e.UserIDs, Name: e.Name,
			AvatarKey: e.AvatarKey, Role: chatv1.Role(e.Role), SilenceAll: e.SilenceAll, Attributes: e.Attributes,
		}
	}
	if r := m.Content.Reaction; r != nil {
		pb.Reaction = &chatv1.ReactionChange{Emoji: r.Emoji, Removed: r.Removed, Count: count32(r.Count)}
	}
	pb.Reactions = ReactionCounts(m.Reactions)
	return pb
}

// ReactionCounts converts the reactions to a message.
func ReactionCounts(list []chat.ReactionCount) []*chatv1.ReactionCount {
	var out []*chatv1.ReactionCount
	for _, r := range list {
		out = append(out, &chatv1.ReactionCount{Emoji: r.Emoji, Count: count32(r.Count), Mine: r.Mine})
	}
	return out
}

// Reacted converts the event of a reaction, nil when it changed nothing,
// and the reactions after it.
func Reacted(r chats.Reacted) (*chatv1.Message, []*chatv1.ReactionCount) {
	counts := ReactionCounts(r.Reactions)
	if r.Event == nil {
		return nil, counts
	}
	return Message(*r.Event), counts
}

// Reactions converts a page of who reacted.
func Reactions(list []chat.Reaction, next string) *chatv1.ListReactionsResponse {
	pb := &chatv1.ListReactionsResponse{NextPageToken: next}
	for _, r := range list {
		pb.Reactions = append(pb.Reactions, &chatv1.Reaction{UserId: r.UserID, Emoji: r.Emoji, CreateTime: Timestamp(r.At)})
	}
	return pb
}

// Messages converts messages.
func Messages(ms []chat.Message) []*chatv1.Message {
	out := make([]*chatv1.Message, len(ms))
	for i, m := range ms {
		out[i] = Message(m)
	}
	return out
}

// Change converts a change log entry.
func Change(c chat.Change) *chatv1.Change {
	pb := &chatv1.Change{
		Seq: c.Seq, Type: chatv1.ChangeType(c.Type), ConversationId: c.ConversationID, Time: Timestamp(c.At),
		ReadSeq: c.Data.ReadSeq, UnreadCount: c.Data.Unread, Muted: c.Data.Muted, Role: chatv1.Role(c.Data.Role),
		UserId: c.Data.UserID, SilenceUntil: Timestamp(c.Data.SilencedUntil), ClearedThrough: c.Data.ClearedThrough,
	}
	if c.Type == chat.ChangePinned {
		pb.Pinned, pb.PinTime = !c.Data.PinnedAt.IsZero(), Timestamp(c.Data.PinnedAt)
	}
	if c.Data.View != nil {
		pb.Conversation = Conversation(*c.Data.View)
	}
	return pb
}

// Order converts the order of ListConversations; an order lark does not
// know becomes one that ListViews refuses.
func Order(o chatv1.ConversationOrder) chats.ListOrder {
	switch o {
	case chatv1.ConversationOrder_CONVERSATION_ORDER_UNSPECIFIED:
		return chats.ByUpdate
	case chatv1.ConversationOrder_CONVERSATION_ORDER_PINNED_FIRST:
		return chats.PinnedFirst
	}
	return -1
}

// Cleared converts the state after ClearHistory.
func Cleared(c chats.Cleared) *chatv1.ClearHistoryResponse {
	return &chatv1.ClearHistoryResponse{ClearedThrough: c.ClearedThrough, ReadSeq: c.ReadSeq, UnreadCount: c.Unread}
}

// Sync converts the result of a sync.
func Sync(r chats.SyncResult) *chatv1.SyncResponse {
	pb := &chatv1.SyncResponse{Cursor: r.Cursor, HasMore: r.HasMore}
	for _, c := range r.Changes {
		pb.Changes = append(pb.Changes, Change(c))
	}
	for _, c := range r.Conversations {
		pb.Conversations = append(pb.Conversations, Activity(c))
	}
	return pb
}

// Draft returns the message that a request asks to send.
func Draft(r *chatv1.SendMessageRequest) chats.SendInput {
	content := chat.Content{Text: r.GetText(), Mentions: r.GetMentions(), MentionAll: r.GetMentionAll()}
	if a := r.GetAttachment(); a != nil {
		content.Attachment = &chat.Attachment{
			Key: a.GetKey(), ContentType: a.GetContentType(), Size: a.GetSize(), Name: a.GetName(),
			Width: a.GetWidth(), Height: a.GetHeight(), DurationMS: a.GetDurationMs(),
			ThumbnailKey: a.GetThumbnailKey(), Caption: a.GetCaption(),
		}
	}
	if c := r.GetCustom(); c != nil {
		content.Custom = &chat.CustomContent{Type: c.GetType(), Data: c.GetData(), FallbackText: c.GetFallbackText()}
	}
	return chats.SendInput{
		ConversationID: r.GetConversationId(), PeerID: r.GetPeerId(),
		ClientMsgID: r.GetClientMsgId(), Kind: chat.Enum[chat.Kind](r.GetKind()), Content: content,
		ReplyToSeq: r.GetReplyToSeq(),
	}
}

// Edit returns the new text and mentions that a request asks for.
func Edit(r *chatv1.EditMessageRequest) chats.EditInput {
	return chats.EditInput{Text: r.GetText(), Mentions: r.GetMentions(), MentionAll: r.GetMentionAll()}
}

// Pull converts the result of reading messages.
func Pull(r chats.PullResult) *chatv1.PullMessagesResponse {
	return &chatv1.PullMessagesResponse{Messages: Messages(r.Messages), MaxSeq: r.MaxSeq, HasMore: r.HasMore}
}

// SearchInput returns the search that a request asks for.
func SearchInput(r *chatv1.SearchMessagesRequest) (chats.SearchInput, error) {
	in := chats.SearchInput{
		Query: r.GetQuery(), ConversationID: r.GetConversationId(), SenderID: r.GetSenderId(),
		Size: int(r.GetPageSize()), Token: r.GetPageToken(),
	}
	for _, k := range r.GetKinds() {
		in.Kinds = append(in.Kinds, chat.Enum[chat.Kind](k))
	}
	for _, b := range []struct {
		field string
		at    *timestamppb.Timestamp
		to    *time.Time
	}{{"start_time", r.GetStartTime(), &in.From}, {"end_time", r.GetEndTime(), &in.Until}} {
		if b.at == nil {
			continue
		}
		if !b.at.IsValid() {
			return in, chat.Invalid(b.field, b.field+" is not a valid time")
		}
		*b.to = b.at.AsTime()
	}
	return in, nil
}

// Found converts a page of a search.
func Found(found []chat.Found, next string) *chatv1.SearchMessagesResponse {
	pb := &chatv1.SearchMessagesResponse{NextPageToken: next}
	for _, f := range found {
		hit := &chatv1.SearchHit{Message: Message(f.Message)}
		for _, h := range f.Highlights {
			hit.Highlights = append(hit.Highlights, &chatv1.Highlight{Field: chatv1.SearchField(h.Field), Start: count32(h.Start), End: count32(h.End)})
		}
		pb.Hits = append(pb.Hits, hit)
	}
	return pb
}

// Upload converts a presigned upload.
func Upload(u chats.Upload) *chatv1.CreateUploadResponse {
	return &chatv1.CreateUploadResponse{
		Key: u.Key, Method: u.Method, Url: u.URL, Headers: u.Headers, Fields: u.Fields, ExpireTime: Timestamp(u.Expires),
	}
}

// UploadInput returns the upload that a request asks for.
func UploadInput(r *chatv1.CreateUploadRequest) chats.UploadInput {
	return chats.UploadInput{
		ConversationID: r.GetConversationId(), Kind: chat.Enum[chat.Kind](r.GetKind()), ContentType: r.GetContentType(),
		Size: r.GetSize(), Post: r.GetMethod() == chatv1.UploadMethod_UPLOAD_METHOD_POST,
	}
}

// DirectAccess converts whether a pair may talk directly.
func DirectAccess(s chats.DirectAccessState) *chatv1.DirectAccess {
	pb := &chatv1.DirectAccess{Allowed: s.Allowed, Mode: chatv1.DirectAccessMode_DIRECT_ACCESS_MODE_OPEN}
	if s.Mode == chat.AccessRestricted {
		pb.Mode = chatv1.DirectAccessMode_DIRECT_ACCESS_MODE_RESTRICTED
	}
	if d := s.Decision; d != nil {
		pb.Decision = chatv1.DirectAccessDecision_DIRECT_ACCESS_DECISION_DENY
		if d.Allowed {
			pb.Decision = chatv1.DirectAccessDecision_DIRECT_ACCESS_DECISION_ALLOW
		}
		pb.Revision, pb.UpdateTime = d.Revision, Timestamp(d.UpdatedAt)
	}
	return pb
}

// SilenceUntil returns the time that a request, a member's or an operator's,
// silences a member until, the zero time when it clears their silence.
func SilenceUntil(r interface {
	GetUntil() *timestamppb.Timestamp
	GetClear() bool
}) (time.Time, error) {
	switch {
	case r.GetClear() && r.GetUntil() == nil:
		return time.Time{}, nil
	case !r.GetClear() && r.GetUntil() != nil && r.GetUntil().IsValid():
		return r.GetUntil().AsTime(), nil
	}
	return time.Time{}, chat.Invalid("until", "set until, or clear, but not both")
}

// Index converts a stream's piece index, kept within the API's int32.
func Index(i int) int32 { return count32(i) }

// Stream converts a stream.
func Stream(s chat.Stream) *chatv1.Stream {
	pb := &chatv1.Stream{
		StreamId: s.ID, ConversationId: s.ConversationID, SenderId: s.SenderID, ClientMsgId: s.ClientMsgID,
		Text: s.Text, NextIndex: count32(s.NextIndex), State: chatv1.StreamState(s.State), Seq: s.Seq,
		ReplyToSeq: s.ReplyToSeq, Mentions: s.Mentions, MentionAll: s.MentionAll, CreateTime: Timestamp(s.CreatedAt),
	}
	if s.State == chat.StreamActive {
		pb.ExpireTime = Timestamp(s.ExpiresAt)
	}
	return pb
}

// Streams converts streams.
func Streams(list []chat.Stream) []*chatv1.Stream {
	out := make([]*chatv1.Stream, len(list))
	for i, s := range list {
		out[i] = Stream(s)
	}
	return out
}

// StreamInput returns the stream that a request starts.
func StreamInput(r *chatv1.StartStreamRequest) chats.StreamInput {
	return chats.StreamInput{
		ConversationID: r.GetConversationId(), ClientMsgID: r.GetClientMsgId(),
		Mentions: r.GetMentions(), MentionAll: r.GetMentionAll(), ReplyToSeq: r.GetReplyToSeq(),
	}
}

// Filter returns the attribute filter of a list request, nil for none. A
// key without a value, or a value without a key, is a filter that
// ListViews refuses.
func Filter(r *chatv1.ListConversationsRequest) *chats.AttributeFilter {
	if r.GetAttributeKey() == "" && r.GetAttributeValue() == "" {
		return nil
	}
	return &chats.AttributeFilter{Key: r.GetAttributeKey(), Value: r.GetAttributeValue()}
}

// Appended converts a stream after an append.
func Appended(a chats.Appended) *chatv1.AppendStreamResponse {
	return &chatv1.AppendStreamResponse{
		NextIndex: count32(a.Stream.NextIndex), Duplicate: a.Duplicate, ExpireTime: Timestamp(a.Stream.ExpiresAt),
	}
}
