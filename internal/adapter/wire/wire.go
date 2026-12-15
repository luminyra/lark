// Package wire converts between lark's domain types and the protobuf
// messages of lark.chat.v1, which both the HTTP API and the socket commands
// carry.
package wire

import (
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

// Conversation returns a conversation as the member of v sees it.
func Conversation(v chat.View) *chatv1.Conversation {
	pb := conversation(v.Conversation)
	m := v.Member
	if m.UserID != "" {
		pb.PeerId = v.Conversation.Peer(m.UserID)
		pb.Membership = &chatv1.Membership{
			Role: chatv1.Role(m.Role), ReadSeq: m.ReadSeq, UnreadCount: m.Unread(v.Conversation), Muted: m.Muted,
			JoinSeq: m.JoinSeq, Hidden: m.Hidden, JoinTime: Timestamp(m.JoinedAt),
		}
	}
	return pb
}

func conversation(c chat.Conversation) *chatv1.Conversation {
	return &chatv1.Conversation{
		ConversationId: c.ID, Type: chatv1.ConversationType(c.Type), Name: c.Name, AvatarKey: c.AvatarKey,
		OwnerId: c.OwnerID, MaxSeq: c.MaxSeq, MemberCount: count32(c.MemberCount),
		CreateTime: Timestamp(c.CreatedAt), UpdateTime: Timestamp(c.UpdatedAt),
	}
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
	}
}

// Member returns a member as a member list shows them.
func Member(m chat.Membership) *chatv1.Member {
	return &chatv1.Member{UserId: m.UserID, Role: chatv1.Role(m.Role), JoinTime: Timestamp(m.JoinedAt)}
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
		Mentions: m.Content.Mentions, MentionAll: m.Content.MentionAll, ReplyToSeq: m.ReplyToSeq,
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
			AvatarKey: e.AvatarKey, Role: chatv1.Role(e.Role),
		}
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
	}
	if c.Data.View != nil {
		pb.Conversation = Conversation(*c.Data.View)
	}
	return pb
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
