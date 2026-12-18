package chats

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/lark/internal/domain/chat"
)

// CreateDirect returns the caller's direct conversation with peer,
// creating it the first time with both of them as members, when the app
// lets the pair talk. An existing conversation is returned as it is: its
// history stays readable after access is revoked, while writing to it is
// refused.
func (s *Service) CreateDirect(ctx context.Context, caller Caller, peer string) (chat.View, error) {
	if err := checkPeer(caller, peer); err != nil {
		return chat.View{}, err
	}
	var view chat.View
	err := s.o.Store.Tx(ctx, func(ctx context.Context) (err error) {
		view, err = s.openDirect(ctx, caller, peer)
		return err
	})
	return view, err
}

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
// conversation it creates is announced with the rest of the transaction,
// so that when the transaction rolls back, as when the first message of
// Send turns out invalid, nothing of it remains.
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
	if err := s.announce(ctx, ConversationEvent{Conversation: c, Actor: caller.User, Members: []string{caller.User, peer}}); err != nil {
		return chat.View{}, err
	}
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

// GroupInput describes a new group.
type GroupInput struct {
	Name      string
	AvatarKey string
	MemberIDs []string
}

// CreateGroup makes a group owned by the caller, with the members named.
func (s *Service) CreateGroup(ctx context.Context, caller Caller, in GroupInput) (chat.View, error) {
	name, err := chat.CheckName(in.Name)
	if err != nil {
		return chat.View{}, err
	}
	if err := checkAvatar(caller.App, 0, in.AvatarKey); err != nil {
		return chat.View{}, err
	}
	others, err := chat.Users("member_ids", in.MemberIDs, caller.User)
	if err != nil {
		return chat.View{}, err
	}
	if len(others) > 0 && s.policy(caller.App).AdminAdditions {
		// Members join through the app's backend alone.
		return chat.View{}, chat.ErrForbidden
	}
	if err := s.o.Groups.Fits(1, len(others)); err != nil {
		return chat.View{}, err
	}
	var view chat.View
	err = s.o.Store.Tx(ctx, func(ctx context.Context) error {
		id, err := s.o.IDs.Next()
		if err != nil {
			return err
		}
		now := s.now()
		c := chat.Conversation{
			ID: id, App: caller.App, Type: chat.Group, Name: name, AvatarKey: in.AvatarKey, OwnerID: caller.User,
			MemberCount: 1 + len(others), CreatedAt: now, UpdatedAt: now,
		}
		if err := s.o.Store.InsertConversation(ctx, c); err != nil {
			return err
		}
		members := []chat.Membership{s.newMember(c, caller.User, chat.Owner, 1)}
		for _, user := range others {
			members = append(members, s.newMember(c, user, chat.Member, 1))
		}
		if err := s.o.Store.InsertMembers(ctx, members); err != nil {
			return err
		}
		if _, err := s.system(ctx, &c, caller, chat.SystemEvent{Type: chat.Created, UserIDs: others, Name: name}); err != nil {
			return err
		}
		changes := make([]chat.Change, len(members))
		for i, m := range members {
			changes[i] = joined(c, m)
		}
		view = chat.View{Conversation: c, Member: members[0]}
		return s.record(ctx, caller, changes...)
	})
	return view, err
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

// SetPinned pins a conversation to the top of the caller's list, or unpins
// it. Pinning again keeps the first time, so the order stays. The caller's
// devices hear of it in their change log.
func (s *Service) SetPinned(ctx context.Context, caller Caller, id int64, pinned bool) (time.Time, error) {
	if err := checkID(id); err != nil {
		return time.Time{}, err
	}
	var at time.Time
	err := s.o.Store.Tx(ctx, func(ctx context.Context) error {
		c, m, err := s.member(ctx, caller, id, false)
		if err != nil {
			return err
		}
		var changed bool
		if at, changed, err = s.o.Store.SetPinned(ctx, c.ID, m.UserID, pinned); err != nil {
			return err
		}
		if !changed {
			// As it was, or as another device left it meanwhile.
			m, err = s.o.Store.Member(ctx, c.ID, m.UserID)
			at = m.PinnedAt
			return err
		}
		return s.record(ctx, caller, change(c, caller.User, chat.ChangePinned, chat.ChangeData{PinnedAt: at}))
	})
	return at, err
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

// UpdateGroup renames a group or changes its picture; nil leaves either as
// it is. A System message tells the members.
func (s *Service) UpdateGroup(ctx context.Context, caller Caller, id int64, name, avatar *string) (chat.View, error) {
	if err := checkID(id); err != nil {
		return chat.View{}, err
	}
	if name != nil {
		checked, err := chat.CheckName(*name)
		if err != nil {
			return chat.View{}, err
		}
		name = &checked
	}
	if avatar != nil {
		if err := checkAvatar(caller.App, id, *avatar); err != nil {
			return chat.View{}, err
		}
	}
	var view chat.View
	err := s.o.Store.Tx(ctx, func(ctx context.Context) error {
		c, m, err := s.group(ctx, caller, id)
		if err != nil {
			return err
		}
		if err := chat.CanUpdate(m.Role); err != nil {
			return err
		}
		view = chat.View{Conversation: c, Member: m}
		if (name == nil || *name == c.Name) && (avatar == nil || *avatar == c.AvatarKey) {
			return nil
		}
		if name != nil {
			c.Name = *name
		}
		if avatar != nil {
			c.AvatarKey = *avatar
		}
		_, err = s.system(ctx, &c, caller, chat.SystemEvent{Type: chat.Updated, Name: c.Name, AvatarKey: c.AvatarKey})
		view.Conversation = c
		return err
	})
	return view, err
}

// Disband deletes a group with its messages; its owner alone may. Every
// member's change log records it.
func (s *Service) Disband(ctx context.Context, caller Caller, id int64) error {
	if err := checkID(id); err != nil {
		return err
	}
	return s.o.Store.Tx(ctx, func(ctx context.Context) error {
		c, m, err := s.group(ctx, caller, id)
		if err != nil {
			return err
		}
		if m.Role != chat.Owner {
			return chat.ErrForbidden
		}
		return s.disband(ctx, caller, c)
	})
}

func (s *Service) disband(ctx context.Context, actor Caller, c chat.Conversation) error {
	members, err := s.o.Store.Members(ctx, c.ID)
	if err != nil {
		return err
	}
	changes := make([]chat.Change, 0, len(members)+1)
	for _, m := range members {
		changes = append(changes, change(c, m.UserID, chat.ChangeDisbanded, chat.ChangeData{}))
	}
	if !slices.ContainsFunc(members, func(m chat.Membership) bool { return m.UserID == actor.User }) {
		// The last member, who left.
		changes = append(changes, change(c, actor.User, chat.ChangeLeft, chat.ChangeData{}))
	}
	if err := s.o.Store.DeleteConversation(ctx, c.ID); err != nil {
		return err
	}
	if err := s.record(ctx, actor, changes...); err != nil {
		return err
	}
	return s.announce(ctx, ConversationEvent{Conversation: c, Disbanded: true, Actor: actor.User})
}

// Hide takes a conversation off the caller's list until its next message.
func (s *Service) Hide(ctx context.Context, caller Caller, id int64) error {
	return s.setFlag(ctx, caller, id, chat.ChangeHidden, func(m *chat.Membership) bool {
		changed := !m.Hidden
		m.Hidden = true
		return changed
	})
}

// SetMuted turns push notifications of a conversation off or on for the
// caller.
func (s *Service) SetMuted(ctx context.Context, caller Caller, id int64, muted bool) error {
	return s.setFlag(ctx, caller, id, chat.ChangeMuted, func(m *chat.Membership) bool {
		changed := m.Muted != muted
		m.Muted = muted
		return changed
	})
}

func (s *Service) setFlag(ctx context.Context, caller Caller, id int64, t chat.ChangeType, set func(*chat.Membership) bool) error {
	if err := checkID(id); err != nil {
		return err
	}
	return s.o.Store.Tx(ctx, func(ctx context.Context) error {
		c, m, err := s.member(ctx, caller, id, false)
		if err != nil || !set(&m) {
			return err
		}
		if err := s.o.Store.UpdateMember(ctx, m); err != nil {
			return err
		}
		return s.record(ctx, caller, change(c, caller.User, t, chat.ChangeData{Muted: m.Muted}))
	})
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

// AddMembers adds users to a group and returns those who were not members
// yet. They read the group from the System message that tells of them. In
// an app whose backend adds members, users add none.
func (s *Service) AddMembers(ctx context.Context, caller Caller, id int64, users []string) ([]string, error) {
	if err := checkID(id); err != nil {
		return nil, err
	}
	users, err := chat.Users("user_ids", users, caller.User)
	if err != nil {
		return nil, err
	}
	if len(users) == 0 {
		return nil, chat.Invalid("user_ids", "user_ids must name someone else")
	}
	if s.policy(caller.App).AdminAdditions {
		return nil, chat.ErrForbidden
	}
	var added []string
	err = s.o.Store.Tx(ctx, func(ctx context.Context) error {
		c, m, err := s.group(ctx, caller, id)
		if err != nil {
			return err
		}
		if err := s.o.Groups.CanAdd(m.Role); err != nil {
			return err
		}
		added, err = s.add(ctx, caller, c, users)
		return err
	})
	return added, err
}

// AdminAddMembers adds users to a group of the admin's app, on the
// authority of its backend, and returns those who were not members yet.
// The group's size limit applies; the System message has no actor.
func (s *Service) AdminAddMembers(ctx context.Context, admin Admin, id int64, users []string) ([]string, error) {
	if err := checkID(id); err != nil {
		return nil, err
	}
	users, err := chat.Users("user_ids", users, "")
	if err != nil {
		return nil, err
	}
	if len(users) == 0 {
		return nil, chat.Invalid("user_ids", "user_ids must name someone")
	}
	var added []string
	err = s.o.Store.Tx(ctx, func(ctx context.Context) error {
		c, err := s.o.Store.LockConversation(ctx, admin.App, id)
		if err != nil {
			return err
		}
		if !c.IsGroup() {
			return chat.ErrNotGroup
		}
		added, err = s.add(ctx, Caller{App: admin.App}, c, users)
		return err
	})
	return added, err
}

// add adds those of users who are not members yet to c, a group that the
// transaction has locked, for actor, and returns them.
func (s *Service) add(ctx context.Context, actor Caller, c chat.Conversation, users []string) ([]string, error) {
	members, err := s.o.Store.Members(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	added := slices.DeleteFunc(users, func(user string) bool {
		return slices.ContainsFunc(members, func(m chat.Membership) bool { return m.UserID == user })
	})
	if len(added) == 0 {
		return nil, nil
	}
	if err := s.o.Groups.Fits(c.MemberCount, len(added)); err != nil {
		return nil, err
	}
	c.MemberCount += len(added)
	event, err := s.system(ctx, &c, actor, chat.SystemEvent{Type: chat.Joined, UserIDs: added})
	if err != nil {
		return nil, err
	}
	fresh := make([]chat.Membership, len(added))
	changes := make([]chat.Change, len(added))
	for i, user := range added {
		fresh[i] = s.newMember(c, user, chat.Member, event.Seq)
		changes[i] = joined(c, fresh[i])
	}
	if err := s.o.Store.InsertMembers(ctx, fresh); err != nil {
		return nil, err
	}
	return added, s.record(ctx, actor, changes...)
}

// RemoveMember removes another member from a group: the owner removes
// anyone, admins remove members. The removed user hears of it through the
// System message and their change log.
func (s *Service) RemoveMember(ctx context.Context, caller Caller, id int64, user string) error {
	if err := checkID(id); err != nil {
		return err
	}
	if err := chat.CheckUser("user_id", user); err != nil {
		return err
	}
	if user == caller.User {
		return chat.Invalid("user_id", "leave the conversation instead")
	}
	return s.o.Store.Tx(ctx, func(ctx context.Context) error {
		c, m, err := s.group(ctx, caller, id)
		if err != nil {
			return err
		}
		target, err := s.o.Store.Member(ctx, c.ID, user)
		if err != nil {
			return err
		}
		if err := chat.CanRemove(m.Role, target.Role); err != nil {
			return err
		}
		if err := s.o.Store.DeleteMember(ctx, c.ID, user); err != nil {
			return err
		}
		c.MemberCount--
		if _, err := s.system(ctx, &c, caller, chat.SystemEvent{Type: chat.Removed, UserIDs: []string{user}}, user); err != nil {
			return err
		}
		return s.record(ctx, caller, change(c, user, chat.ChangeRemoved, chat.ChangeData{}))
	})
}

// Leave takes the caller out of a group. An owner who leaves hands the
// group to the admin who joined first, or else the member who joined
// first; the last member to leave disbands it.
func (s *Service) Leave(ctx context.Context, caller Caller, id int64) error {
	if err := checkID(id); err != nil {
		return err
	}
	return s.o.Store.Tx(ctx, func(ctx context.Context) error {
		c, m, err := s.group(ctx, caller, id)
		if err != nil {
			return err
		}
		return s.leave(ctx, caller, c, m)
	})
}

func (s *Service) leave(ctx context.Context, actor Caller, c chat.Conversation, m chat.Membership) error {
	if err := s.o.Store.DeleteMember(ctx, c.ID, m.UserID); err != nil {
		return err
	}
	if c.MemberCount <= 1 {
		return s.disband(ctx, actor, c)
	}
	c.MemberCount--
	changes := []chat.Change{change(c, m.UserID, chat.ChangeLeft, chat.ChangeData{})}
	if m.Role == chat.Owner {
		members, err := s.o.Store.Members(ctx, c.ID)
		if err != nil {
			return err
		}
		heir, ok := chat.Successor(members, m.UserID)
		if !ok {
			return s.disband(ctx, actor, c)
		}
		heir.Role, c.OwnerID = chat.Owner, heir.UserID
		if err := s.o.Store.UpdateMember(ctx, heir); err != nil {
			return err
		}
		if err := s.unsilence(ctx, &heir); err != nil {
			return err
		}
		if _, err := s.system(ctx, &c, actor, chat.SystemEvent{Type: chat.OwnerChanged, UserIDs: []string{heir.UserID}}); err != nil {
			return err
		}
		changes = append(changes, change(c, heir.UserID, chat.ChangeRoleChanged, chat.ChangeData{Role: chat.Owner, View: &chat.View{Conversation: c, Member: heir}}))
	}
	if _, err := s.system(ctx, &c, actor, chat.SystemEvent{Type: chat.Left}, m.UserID); err != nil {
		return err
	}
	return s.record(ctx, actor, changes...)
}

// SetRole makes a member of a group an admin or a plain member; the owner
// alone may.
func (s *Service) SetRole(ctx context.Context, caller Caller, id int64, user string, role chat.Role) error {
	if err := checkID(id); err != nil {
		return err
	}
	if err := chat.CheckUser("user_id", user); err != nil {
		return err
	}
	return s.o.Store.Tx(ctx, func(ctx context.Context) error {
		c, m, err := s.group(ctx, caller, id)
		if err != nil {
			return err
		}
		target, err := s.o.Store.Member(ctx, c.ID, user)
		if err != nil {
			return err
		}
		if err := chat.CanSetRole(m.Role, target.Role, role); err != nil || target.Role == role {
			return err
		}
		target.Role = role
		if err := s.o.Store.UpdateMember(ctx, target); err != nil {
			return err
		}
		if _, err := s.system(ctx, &c, caller, chat.SystemEvent{Type: chat.RoleChanged, UserIDs: []string{user}, Role: role}); err != nil {
			return err
		}
		return s.record(ctx, caller, change(c, user, chat.ChangeRoleChanged, chat.ChangeData{Role: role, View: &chat.View{Conversation: c, Member: target}}))
	})
}

// Transfer hands a group to another member and makes the caller, its
// owner, an admin.
func (s *Service) Transfer(ctx context.Context, caller Caller, id int64, user string) error {
	if err := checkID(id); err != nil {
		return err
	}
	if err := chat.CheckUser("user_id", user); err != nil {
		return err
	}
	if user == caller.User {
		return chat.Invalid("user_id", "user_id must be another member")
	}
	return s.o.Store.Tx(ctx, func(ctx context.Context) error {
		c, m, err := s.group(ctx, caller, id)
		if err != nil {
			return err
		}
		if m.Role != chat.Owner {
			return chat.ErrForbidden
		}
		heir, err := s.o.Store.Member(ctx, c.ID, user)
		if err != nil {
			return err
		}
		heir.Role, m.Role, c.OwnerID = chat.Owner, chat.Admin, user
		for _, member := range []chat.Membership{heir, m} {
			if err := s.o.Store.UpdateMember(ctx, member); err != nil {
				return err
			}
		}
		if err := s.unsilence(ctx, &heir); err != nil {
			return err
		}
		if _, err := s.system(ctx, &c, caller, chat.SystemEvent{Type: chat.OwnerChanged, UserIDs: []string{user}}); err != nil {
			return err
		}
		return s.record(ctx, caller,
			change(c, user, chat.ChangeRoleChanged, chat.ChangeData{Role: chat.Owner, View: &chat.View{Conversation: c, Member: heir}}),
			change(c, caller.User, chat.ChangeRoleChanged, chat.ChangeData{Role: chat.Admin, View: &chat.View{Conversation: c, Member: m}}))
	})
}
