package lark

import (
	"cmp"
	"context"
	"iter"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"google.golang.org/protobuf/proto"
)

// Text is a text message to send.
type Text struct {
	// ConversationID is the conversation, or 0 with PeerID.
	ConversationID int64
	// PeerID is the other user of a direct conversation, instead of
	// ConversationID; lark creates the conversation if need be.
	PeerID string
	// ClientMsgID names the message, such as a UUID. Required: a retry
	// with the same ID returns the first message.
	ClientMsgID string
	Text        string
	// Mentions are the IDs of the users or agents the message addresses.
	Mentions []string
	// MentionAll addresses every member of a group.
	MentionAll bool
	// ReplyToSeq is the seq of the message this one answers, or 0.
	ReplyToSeq int64
}

// SendText sends a text message, and reports whether it was sent before
// with the same ClientMsgID, in which case the message is the first one.
func (c *Client) SendText(ctx context.Context, t Text) (msg *chatv1.Message, duplicate bool, err error) {
	resp, err := c.Chat.SendMessage(ctx, &chatv1.SendMessageRequest{
		ConversationId: t.ConversationID, PeerId: t.PeerID, ClientMsgId: t.ClientMsgID,
		Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: t.Text,
		Mentions: t.Mentions, MentionAll: t.MentionAll, ReplyToSeq: t.ReplyToSeq,
	})
	if err != nil {
		return nil, false, err
	}
	return resp.GetMessage(), resp.GetDuplicate(), nil
}

// Group is a group to create.
type Group struct {
	Name string
	// AvatarKey is the object key of its picture, from CreateUpload.
	AvatarKey string
	// MemberIDs are the members besides the owner.
	MemberIDs []string
	// ClientGroupID names the group, such as a UUID or the ID of what the
	// group is for, so that a retry returns the first group instead of
	// making another. Empty makes a new group each time.
	ClientGroupID string
}

// CreateGroup makes a group owned by the caller. With a ClientGroupID that
// the caller created a group with before, it returns that group as it is
// now. That fails with LARK_NOT_MEMBER when the caller has left it, and with
// LARK_GROUP_DISBANDED once it is gone.
func (c *Client) CreateGroup(ctx context.Context, g Group) (*chatv1.Conversation, error) {
	return c.Chat.CreateGroup(ctx, &chatv1.CreateGroupRequest{
		Name: g.Name, AvatarKey: g.AvatarKey, MemberIds: g.MemberIDs, ClientGroupId: g.ClientGroupID,
	})
}

// CreateGroupFor makes, with the client's admin key, a group of the key's
// app that owner owns, with its attributes from the start, and reports
// whether it was made before with the same ClientGroupID, in which case the
// group is that one as it is now. The app's backends share their
// ClientGroupIDs, apart from those of users.
func (c *Client) CreateGroupFor(ctx context.Context, owner string, g Group, attributes map[string]string) (group *chatv1.Conversation, duplicate bool, err error) {
	resp, err := c.Admin.CreateGroup(ctx, &chatv1.AdminServiceCreateGroupRequest{
		OwnerId: owner, Name: g.Name, AvatarKey: g.AvatarKey, MemberIds: g.MemberIDs, Attributes: attributes, ClientGroupId: g.ClientGroupID,
	})
	if err != nil {
		return nil, false, err
	}
	return resp.GetConversation(), resp.GetDuplicate(), nil
}

// Rules returns the rules and limits of the caller's app as they are now, such
// as how long a message may be edited. Operators change them while lark runs.
func (c *Client) Rules(ctx context.Context) (*chatv1.Rules, error) {
	return c.Chat.GetRules(ctx, &chatv1.GetRulesRequest{})
}

// NotificationSettings returns which push notifications the caller gets and
// what they show.
func (c *Client) NotificationSettings(ctx context.Context) (*chatv1.NotificationSettings, error) {
	return c.Chat.GetNotificationSettings(ctx, &chatv1.GetNotificationSettingsRequest{})
}

// UpdateNotificationSettings replaces all of the caller's notification
// settings, and returns them as they are then. What s leaves out takes its
// default.
func (c *Client) UpdateNotificationSettings(ctx context.Context, s *chatv1.NotificationSettings) (*chatv1.NotificationSettings, error) {
	return c.Chat.UpdateNotificationSettings(ctx, &chatv1.UpdateNotificationSettingsRequest{Settings: s})
}

// MarkUnread marks a conversation unread for the caller, on all their
// devices, until they mark it read or send a message in it. A retry is
// harmless.
func (c *Client) MarkUnread(ctx context.Context, conversationID int64) error {
	_, err := c.Chat.MarkUnread(ctx, &chatv1.MarkUnreadRequest{ConversationId: conversationID})
	return err
}

// ReportMessages reports messages of others in a conversation of the caller
// to the operators of lark, in an app that has reports on: kind is one of
// the app's kinds of report, note what the caller adds, or "", and seqs name 1 to
// 20 messages. It returns the ID of the report, and whether the caller has
// reported the same messages before and that report is still open, in which
// case it is that one, so a retry is harmless.
func (c *Client) ReportMessages(ctx context.Context, conversationID int64, kind, note string, seqs ...int64) (id int64, duplicate bool, err error) {
	resp, err := c.Chat.ReportMessages(ctx, &chatv1.ReportMessagesRequest{ConversationId: conversationID, Seqs: seqs, Kind: kind, Note: note})
	if err != nil {
		return 0, false, err
	}
	return resp.GetReportId(), resp.GetDuplicate(), nil
}

// History yields the messages of a conversation from the seq from, forward
// or, with backward, back towards the first; from 0 backward starts at the
// newest. It reads a page of limit at a time, 0 meaning lark's default, and
// stops at the first error, which it yields.
func (c *Client) History(ctx context.Context, conversationID, from int64, backward bool, limit int32) iter.Seq2[*chatv1.Message, error] {
	direction := chatv1.Direction_DIRECTION_FORWARD
	if backward {
		direction = chatv1.Direction_DIRECTION_BACKWARD
	}
	return func(yield func(*chatv1.Message, error) bool) {
		for {
			resp, err := c.Chat.PullMessages(ctx, &chatv1.PullMessagesRequest{
				ConversationId: conversationID, FromSeq: from, Limit: limit, Direction: direction,
			})
			if err != nil {
				yield(nil, err)
				return
			}
			messages := resp.GetMessages()
			for _, m := range messages {
				if !yield(m, nil) {
					return
				}
			}
			if !resp.GetHasMore() || len(messages) == 0 {
				return
			}
			last := messages[len(messages)-1].GetSeq()
			if from = last + 1; backward {
				from = last - 1
			}
			if from < 1 {
				return
			}
		}
	}
}

// Conversations yields the caller's conversations, a page of pageSize at a
// time, 0 meaning lark's default, and stops at the first error, which it
// yields.
func (c *Client) Conversations(ctx context.Context, pageSize int32) iter.Seq2[*chatv1.Conversation, error] {
	return pages(func(token string) ([]*chatv1.Conversation, string, error) {
		resp, err := c.Chat.ListConversations(ctx, &chatv1.ListConversationsRequest{PageSize: pageSize, PageToken: token})
		return resp.GetConversations(), resp.GetNextPageToken(), err
	})
}

// React adds an emoji of the caller's to the message at seq and returns the
// message's reactions, or, with an emoji that is there already, returns
// them unchanged, so a retry is harmless.
func (c *Client) React(ctx context.Context, conversationID, seq int64, emoji string) ([]*chatv1.ReactionCount, error) {
	resp, err := c.Chat.AddReaction(ctx, &chatv1.AddReactionRequest{ConversationId: conversationID, Seq: seq, Emoji: emoji})
	return resp.GetReactions(), err
}

// Unreact takes an emoji of the caller's back from the message at seq, if it
// is there, and returns the message's reactions.
func (c *Client) Unreact(ctx context.Context, conversationID, seq int64, emoji string) ([]*chatv1.ReactionCount, error) {
	resp, err := c.Chat.RemoveReaction(ctx, &chatv1.RemoveReactionRequest{ConversationId: conversationID, Seq: seq, Emoji: emoji})
	return resp.GetReactions(), err
}

// Reactions yields who reacted to the message at seq, the oldest reaction
// first, with emoji or, when it is empty, with any, a page of pageSize at a
// time, 0 meaning lark's default, and stops at the first error, which it
// yields.
func (c *Client) Reactions(ctx context.Context, conversationID, seq int64, emoji string, pageSize int32) iter.Seq2[*chatv1.Reaction, error] {
	return pages(func(token string) ([]*chatv1.Reaction, string, error) {
		resp, err := c.Chat.ListReactions(ctx, &chatv1.ListReactionsRequest{ConversationId: conversationID, Seq: seq, Emoji: emoji, PageSize: pageSize, PageToken: token})
		return resp.GetReactions(), resp.GetNextPageToken(), err
	})
}

// Search yields the messages that a search finds among those the caller may
// read, the newest first, a page of r's page_size at a time from r's
// page_token, and stops at the first error, which it yields. It does not
// change r.
func (c *Client) Search(ctx context.Context, r *chatv1.SearchMessagesRequest) iter.Seq2[*chatv1.SearchHit, error] {
	first := r.GetPageToken()
	return pages(func(token string) ([]*chatv1.SearchHit, string, error) {
		req := proto.CloneOf(r)
		req.PageToken = cmp.Or(token, first)
		resp, err := c.Chat.SearchMessages(ctx, req)
		return resp.GetHits(), resp.GetNextPageToken(), err
	})
}

// Members yields the members of a conversation, a page of pageSize at a
// time, 0 meaning lark's default, and stops at the first error, which it
// yields.
func (c *Client) Members(ctx context.Context, conversationID int64, pageSize int32) iter.Seq2[*chatv1.Member, error] {
	return pages(func(token string) ([]*chatv1.Member, string, error) {
		resp, err := c.Chat.ListMembers(ctx, &chatv1.ListMembersRequest{ConversationId: conversationID, PageSize: pageSize, PageToken: token})
		return resp.GetMembers(), resp.GetNextPageToken(), err
	})
}

// SetDirectAccess decides, with the client's admin key, whether user and
// peer may talk directly in the key's app, and returns the state in force
// afterwards and whether the decision took effect: revision must be higher
// than that of the decision in force, and a replay or a late decision
// changes nothing.
func (c *Client) SetDirectAccess(ctx context.Context, user, peer string, allow bool, revision int64) (*chatv1.DirectAccess, bool, error) {
	decision := chatv1.DirectAccessDecision_DIRECT_ACCESS_DECISION_DENY
	if allow {
		decision = chatv1.DirectAccessDecision_DIRECT_ACCESS_DECISION_ALLOW
	}
	resp, err := c.Admin.SetDirectAccess(ctx, &chatv1.SetDirectAccessRequest{UserId: user, PeerId: peer, Decision: decision, Revision: revision})
	if err != nil {
		return nil, false, err
	}
	return resp.GetAccess(), resp.GetApplied(), nil
}

// ConversationsWith yields the caller's conversations whose attribute key
// is value, as Conversations yields them.
func (c *Client) ConversationsWith(ctx context.Context, key, value string, pageSize int32) iter.Seq2[*chatv1.Conversation, error] {
	return pages(func(token string) ([]*chatv1.Conversation, string, error) {
		resp, err := c.Chat.ListConversations(ctx, &chatv1.ListConversationsRequest{
			PageSize: pageSize, PageToken: token, AttributeKey: key, AttributeValue: value,
		})
		return resp.GetConversations(), resp.GetNextPageToken(), err
	})
}

// SetAttributes sets and removes, with the client's admin key, attributes
// of a conversation of the key's app: the backend's own metadata of it,
// such as which agent answers there, that its users cannot change. It
// returns every attribute afterwards and the seq of the ATTRIBUTES_CHANGED
// system message that tells the members' devices, 0 when nothing changed,
// so a retry is harmless.
func (c *Client) SetAttributes(ctx context.Context, conversationID int64, set map[string]string, remove ...string) (map[string]string, int64, error) {
	resp, err := c.Admin.SetConversationAttributes(ctx, &chatv1.SetConversationAttributesRequest{ConversationId: conversationID, Set: set, Remove: remove})
	if err != nil {
		return nil, 0, err
	}
	return resp.GetAttributes(), resp.GetSeq(), nil
}

func pages[T any](list func(token string) ([]T, string, error)) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		token := ""
		for {
			items, next, err := list(token)
			if err != nil {
				var zero T
				yield(zero, err)
				return
			}
			for _, item := range items {
				if !yield(item, nil) {
					return
				}
			}
			if next == "" {
				return
			}
			token = next
		}
	}
}
