package chats

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"

	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/writ"
)

// checkPeer validates the other user of a direct conversation.
func checkPeer(caller Caller, peer string) error {
	if err := chat.CheckUser("peer_id", peer); err != nil {
		return err
	}
	if peer == caller.User {
		return chat.Invalid("peer_id", "peer_id must be someone else")
	}
	return nil
}

// openDirect returns the caller's direct conversation with peer in the
// transaction of ctx. The first time, it creates the conversation with
// both of them as members, unless the app does not let them talk. A
// conversation it creates raises chat.DirectCreated, which commits with the
// rest of the transaction, so that when the transaction rolls back, as
// when the first message of Send turns out invalid, nothing of it remains.
//
// Like every write of a direct conversation, it takes the conversation
// first, here the row it inserts or finds, and then the pair's lock.
func (s *Service) openDirect(ctx context.Context, caller Caller, peer string) (chat.View, error) {
	id, err := s.o.IDs.Next()
	if err != nil {
		return chat.View{}, err
	}
	now := s.now()
	c, created, err := s.o.Store.CreateDirect(ctx, chat.Conversation{
		ID: id, App: caller.App, Type: chat.Direct, DirectKey: chat.DirectKey(caller.User, peer),
		MemberCount: 2, CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		return chat.View{}, err
	}
	if !created {
		m, err := s.o.Store.Member(ctx, c.ID, caller.User)
		return chat.View{Conversation: c, Member: m}, err
	}
	if err := s.writable(ctx, c); err != nil {
		return chat.View{}, err
	}
	members := []chat.Membership{s.newMember(c, caller.User, chat.Member, 1), s.newMember(c, peer, chat.Member, 1)}
	if err := s.o.Store.InsertMembers(ctx, members); err != nil {
		return chat.View{}, err
	}
	if err := s.record(ctx, caller, joined(c, members[0]), joined(c, members[1])); err != nil {
		return chat.View{}, err
	}
	writ.Raise(ctx, chat.DirectOpened(c, caller.User, []string{caller.User, peer}, s.now()))
	return chat.View{Conversation: c, Member: members[0]}, nil
}

// writable checks that the users of c, a direct conversation that the
// transaction has locked or just created, may write to each other: it
// takes the pair's lock, after the conversation's, and checks the pair's
// decision in force. A decision being made waits for the write to commit,
// or the write for the decision. Groups are always writable here.
func (s *Service) writable(ctx context.Context, c chat.Conversation) error {
	if c.IsGroup() {
		return nil
	}
	access, err := s.o.Store.LockPair(ctx, c.App, c.DirectKey)
	if err != nil {
		return err
	}
	return s.policy(c.App).DirectAccess.CheckDirect(access)
}

// directAllowed reports whether the users of c may write to each other in
// it now, reading the pair's decision without its lock: for what is not
// stored, such as typing notices and receipts, and for uploads, whose
// messages are checked again when they are sent. Groups always may.
func (s *Service) directAllowed(ctx context.Context, c chat.Conversation) error {
	if c.IsGroup() {
		return nil
	}
	access, err := s.o.Store.DirectAccess(ctx, c.App, c.DirectKey)
	if err != nil {
		return err
	}
	return s.policy(c.App).DirectAccess.CheckDirect(access)
}

func (s *Service) newMember(c chat.Conversation, user string, role chat.Role, joinSeq int64) chat.Membership {
	return chat.Membership{ConversationID: c.ID, App: c.App, UserID: user, Role: role, JoinSeq: joinSeq, JoinedAt: s.now()}
}

// checkAvatar accepts an empty key, an avatar upload of the app, or an
// upload of the conversation.
func checkAvatar(app string, conversation int64, key string) error {
	if key == "" || chat.ValidObjectKey(key) && (strings.HasPrefix(key, avatarPrefix(app)) || conversation != 0 && strings.HasPrefix(key, attachmentPrefix(app, conversation))) {
		return nil
	}
	return chat.Invalid("avatar_key", "avatar_key must be an upload of this app")
}

func avatarPrefix(app string) string { return app + "/avatars/" }

// Get returns a conversation of the caller.
func (s *Service) Get(ctx context.Context, caller Caller, id int64) (chat.View, error) {
	if err := checkID(id); err != nil {
		return chat.View{}, err
	}
	c, m, err := s.member(ctx, caller, id, false)
	return chat.View{Conversation: c, Member: m}, err
}

// GetView is Get, with the conversation's summary if summary is set.
func (s *Service) GetView(ctx context.Context, caller Caller, id int64, summary bool) (chat.View, error) {
	v, err := s.Get(ctx, caller, id)
	if err != nil || !summary {
		return v, err
	}
	views, err := s.Summarize(ctx, []chat.View{v})
	if err != nil {
		return chat.View{}, err
	}
	return views[0], nil
}

// Page sizes of List and ListMembers.
const (
	defaultConversations = 50
	maxConversations     = 200
	defaultMembers       = 100
	maxMembers           = 500
)

// List returns up to size of the caller's conversations, most recently
// updated first, after the position that token names, and the token of the
// next page, or "" after the last.
func (s *Service) List(ctx context.Context, caller Caller, size int, token string) ([]chat.View, string, error) {
	return s.ListViews(ctx, caller, ListQuery{Size: size, Token: token})
}

// ListQuery asks for a page of conversations.
type ListQuery struct {
	Size  int
	Token string
	Order ListOrder
	// Summary adds the summary of each conversation.
	Summary bool
	// Filter, when set, keeps the conversations with its attribute.
	// Tokens hold no filter: a caller passes the same one on each page.
	Filter *AttributeFilter
}

// pinnedToken prefixes the tokens of PinnedFirst, so that neither order
// takes the other's tokens for its own.
const pinnedToken = "p1."

// ListViews is List in the order the query asks for, with summaries if it
// asks for them.
func (s *Service) ListViews(ctx context.Context, caller Caller, q ListQuery) ([]chat.View, string, error) {
	size, err := pageSize(q.Size, defaultConversations, maxConversations)
	if err != nil {
		return nil, "", err
	}
	if q.Order != ByUpdate && q.Order != PinnedFirst {
		return nil, "", chat.Invalid("order", "order is unknown")
	}
	if err := s.checkFilter(q.Filter); err != nil {
		return nil, "", err
	}
	var after *ViewPosition
	if q.Token != "" {
		token, pinned := strings.CutPrefix(q.Token, pinnedToken)
		if pinned != (q.Order == PinnedFirst) {
			return nil, "", chat.Invalid("page_token", "page_token is of another order")
		}
		after = &ViewPosition{}
		if err := decodeToken(token, after); err != nil {
			return nil, "", err
		}
	}
	views, err := s.o.Store.Views(ctx, caller.App, caller.User, q.Order, q.Filter, after, size+1)
	if err != nil {
		return nil, "", err
	}
	next := ""
	if len(views) > size {
		views = views[:size]
		last := views[size-1]
		pos := ViewPosition{UpdatedAt: last.Conversation.UpdatedAt, ID: last.Conversation.ID}
		prefix := ""
		if q.Order == PinnedFirst {
			pos.PinnedAt, prefix = last.Member.PinnedAt, pinnedToken
		}
		if next, err = encodeToken(pos); err != nil {
			return nil, "", err
		}
		next = prefix + next
	}
	if q.Summary {
		if views, err = s.Summarize(ctx, views); err != nil {
			return nil, "", err
		}
	}
	return views, next, nil
}

// Summarize adds their summaries to views, which are one user's.
func (s *Service) Summarize(ctx context.Context, views []chat.View) ([]chat.View, error) {
	summaries, err := s.o.Store.Summaries(ctx, views)
	if err != nil {
		return nil, err
	}
	for i := range views {
		views[i].Summary = &summaries[i]
	}
	return views, nil
}

func pageSize(size, fallback, most int) (int, error) {
	if size < 0 {
		return 0, chat.Invalid("page_size", "page_size must not be negative")
	}
	if size == 0 {
		return fallback, nil
	}
	return min(size, most), nil
}

func encodeToken(v any) (string, error) {
	data, err := json.Marshal(v)
	return base64.RawURLEncoding.EncodeToString(data), err
}

func decodeToken(token string, v any) error {
	data, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || json.Unmarshal(data, v) != nil {
		return chat.Invalid("page_token", "page_token is invalid")
	}
	return nil
}

// ListMembers returns up to size members of a conversation of the caller,
// in the order they joined, after the member that token names, and the
// token of the next page, or "" after the last.
func (s *Service) ListMembers(ctx context.Context, caller Caller, id int64, size int, token string) ([]chat.Membership, string, error) {
	if err := checkID(id); err != nil {
		return nil, "", err
	}
	size, err := pageSize(size, defaultMembers, maxMembers)
	if err != nil {
		return nil, "", err
	}
	var after MemberPosition
	if token != "" {
		if err := decodeToken(token, &after); err != nil {
			// Accept existing user-only cursors while that membership still exists.
			var legacy string
			if decodeToken(token, &legacy) != nil || legacy == "" {
				return nil, "", err
			}
			if _, _, err := s.member(ctx, caller, id, false); err != nil {
				return nil, "", err
			}
			m, err := s.o.Store.Member(ctx, id, legacy)
			if err != nil {
				return nil, "", err
			}
			after = MemberPosition{m.JoinedAt, m.UserID}
		}
		if after.UserID == "" || after.JoinedAt.IsZero() {
			return nil, "", chat.Invalid("page_token", "page_token is invalid")
		}
	}
	_, self, err := s.member(ctx, caller, id, false)
	if err != nil {
		return nil, "", err
	}
	members, err := s.o.Store.MemberPage(ctx, id, after, size+1)
	if err != nil {
		return nil, "", err
	}
	if self.Role != chat.Owner && self.Role != chat.Admin {
		// Who is silenced is for the owner, the admins and the member.
		for i := range members {
			if members[i].UserID != caller.User {
				members[i].SilencedUntil = time.Time{}
			}
		}
	}
	if len(members) <= size {
		return members, "", nil
	}
	members = members[:size]
	last := members[size-1]
	next, err := encodeToken(MemberPosition{last.JoinedAt, last.UserID})
	return members, next, err
}

// MemberPosition remains usable even after a member leaves.
type MemberPosition struct {
	JoinedAt time.Time
	UserID   string
}
