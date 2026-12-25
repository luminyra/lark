// Package persistence keeps lark's data in PostgreSQL through cask:
// conversations, members, messages, change logs and display names.
package persistence

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
)

// Store implements chats.Store.
type Store struct {
	db *cask.DB
	// index writes the search terms of messages with them.
	index bool
}

// Option changes a Store.
type Option func(*Store)

// Indexed makes a Store index messages for SearchMessages as it writes
// them. Without it, a message that is written has no terms until
// IndexMessages gives it some.
func Indexed(on bool) Option { return func(s *Store) { s.index = on } }

var _ chats.Store = (*Store)(nil)

// New keeps lark's data in db, which must be migrated with migrations.FS.
func New(db *cask.DB, options ...Option) *Store {
	s := &Store{db: db}
	for _, o := range options {
		o(s)
	}
	return s
}

func (s *Store) Tx(ctx context.Context, fn func(ctx context.Context) error) error {
	return s.db.Tx(ctx, fn)
}

func (s *Store) Now(ctx context.Context) (time.Time, error) {
	t, err := s.db.Get[time.Time](ctx, "SELECT now()")
	return t.UTC(), err
}

type conversationPO struct {
	ID          int64                        `db:"id"`
	App         string                       `db:"app_id"`
	Type        int16                        `db:"type"`
	DirectKey   sql.NullString               `db:"direct_key"`
	Name        string                       `db:"name"`
	AvatarKey   string                       `db:"avatar_key"`
	OwnerID     string                       `db:"owner_id"`
	MaxSeq      int64                        `db:"max_seq"`
	MsgCount    int64                        `db:"msg_count"`
	MemberCount int                          `db:"member_count"`
	CreatedAt   time.Time                    `db:"created_at"`
	UpdatedAt   time.Time                    `db:"updated_at"`
	SilenceAll  bool                         `db:"silence_all"`
	Attributes  cask.JSON[map[string]string] `db:"attributes"`
}

var conversationNames = []string{"id", "app_id", "type", "direct_key", "name", "avatar_key", "owner_id", "max_seq", "msg_count", "member_count", "created_at", "updated_at", "silence_all", "attributes"}

var conversationColumns = columns("c", "", conversationNames)

// columns lists the names of table alias, each named as prefix and the
// name, as cask names the columns of a nested struct.
func columns(alias, prefix string, names []string) string {
	var b strings.Builder
	for i, name := range names {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(alias + "." + name)
		if prefix != "" {
			b.WriteString(" AS " + prefix + name)
		}
	}
	return b.String()
}

func (po conversationPO) domain() chat.Conversation {
	return chat.Conversation{
		ID: po.ID, App: po.App, Type: chat.Enum[chat.ConversationType](po.Type), DirectKey: po.DirectKey.String,
		Name: po.Name, AvatarKey: po.AvatarKey, OwnerID: po.OwnerID,
		MaxSeq: po.MaxSeq, MsgCount: po.MsgCount, MemberCount: po.MemberCount,
		CreatedAt: po.CreatedAt.UTC(), UpdatedAt: po.UpdatedAt.UTC(), SilenceAll: po.SilenceAll,
		Attributes: attributes(po.Attributes.V),
	}
}

// attributes returns nil for none, as a conversation without attributes
// has.
func attributes(m map[string]string) map[string]string {
	if len(m) == 0 {
		return nil
	}
	return m
}

// attributesArg is the attributes column of m, an empty object for none.
func attributesArg(m map[string]string) cask.JSON[map[string]string] {
	if m == nil {
		m = map[string]string{}
	}
	return cask.JSON[map[string]string]{V: m}
}

func conversationArgs(c chat.Conversation) cask.Args {
	return cask.Args{
		"id": c.ID, "app": c.App, "type": int16(c.Type), "direct_key": sql.NullString{String: c.DirectKey, Valid: c.DirectKey != ""},
		"name": c.Name, "avatar_key": c.AvatarKey, "owner_id": c.OwnerID, "max_seq": c.MaxSeq, "msg_count": c.MsgCount,
		"member_count": c.MemberCount, "created_at": c.CreatedAt, "attributes": attributesArg(c.Attributes),
	}
}

func (s *Store) conversation(ctx context.Context, app string, id int64, lock string) (chat.Conversation, error) {
	po, err := s.db.Get[conversationPO](ctx, "SELECT "+conversationColumns+" FROM conversations c WHERE c.id = @id AND c.app_id = @app"+lock,
		cask.Args{"id": id, "app": app})
	if errors.Is(err, cask.ErrNotFound) {
		return chat.Conversation{}, chat.ErrNotFound
	}
	return po.domain(), err
}

func (s *Store) LockConversation(ctx context.Context, app string, id int64) (chat.Conversation, error) {
	return s.conversation(ctx, app, id, " FOR UPDATE")
}

func (s *Store) Conversation(ctx context.Context, app string, id int64) (chat.Conversation, error) {
	return s.conversation(ctx, app, id, "")
}

const insertConversation = `
	INSERT INTO conversations (id, app_id, type, direct_key, name, avatar_key, owner_id, max_seq, msg_count, member_count, created_at, updated_at, attributes)
	VALUES (@id, @app, @type, @direct_key, @name, @avatar_key, @owner_id, @max_seq, @msg_count, @member_count, @created_at, now(), @attributes)`

func (s *Store) CreateDirect(ctx context.Context, c chat.Conversation) (chat.Conversation, bool, error) {
	if err := s.served(ctx, c.App); err != nil {
		return chat.Conversation{}, false, err
	}
	result, err := s.db.Exec(ctx, insertConversation+" ON CONFLICT (app_id, direct_key) WHERE direct_key IS NOT NULL DO NOTHING", conversationArgs(c))
	if err != nil {
		return chat.Conversation{}, false, err
	}
	created, err := result.RowsAffected()
	if err != nil {
		return chat.Conversation{}, false, err
	}
	po, err := s.db.Get[conversationPO](ctx, "SELECT "+conversationColumns+" FROM conversations c WHERE c.app_id = @app AND c.direct_key = @key",
		cask.Args{"app": c.App, "key": c.DirectKey})
	return po.domain(), created == 1, err
}

func (s *Store) InsertConversation(ctx context.Context, c chat.Conversation) error {
	if err := s.served(ctx, c.App); err != nil {
		return err
	}
	_, err := s.db.Exec(ctx, insertConversation, conversationArgs(c))
	return err
}

func (s *Store) NextSeq(ctx context.Context, conversation int64) (int64, error) {
	seq, err := s.db.Get[int64](ctx, "UPDATE conversations SET max_seq = max_seq + 1 WHERE id = @id RETURNING max_seq",
		cask.Args{"id": conversation})
	if errors.Is(err, cask.ErrNotFound) {
		return 0, chat.ErrNotFound
	}
	return seq, err
}

func (s *Store) UpdateConversation(ctx context.Context, c chat.Conversation, touch bool) error {
	_, err := s.db.Exec(ctx, `
		UPDATE conversations SET name = @name, avatar_key = @avatar_key, owner_id = @owner_id, max_seq = @max_seq,
			msg_count = @msg_count, member_count = @member_count, silence_all = @silence_all, attributes = @attributes,
			updated_at = CASE WHEN @touch THEN greatest(now(), updated_at) ELSE updated_at END
		WHERE id = @id`, cask.Args{
		"id": c.ID, "name": c.Name, "avatar_key": c.AvatarKey, "owner_id": c.OwnerID, "max_seq": c.MaxSeq,
		"msg_count": c.MsgCount, "member_count": c.MemberCount, "silence_all": c.SilenceAll, "touch": touch,
		"attributes": attributesArg(c.Attributes),
	})
	return err
}

func (s *Store) DeleteConversation(ctx context.Context, id int64) error {
	return s.db.Tx(ctx, func(ctx context.Context) error {
		if _, err := s.db.Exec(ctx, "DELETE FROM conversations WHERE id = @id", cask.Args{"id": id}); err != nil {
			return err
		}
		_, err := s.db.Exec(ctx, "UPDATE client_groups SET disbanded_at = now() WHERE conversation_id = @id", cask.Args{"id": id})
		return err
	})
}

// ClaimGroup waits for a transaction that claims the same client ID, and
// then sees its claim. The update, which changes nothing, returns the claim
// that is there and holds it locked, so the group it names cannot be
// disbanded before the transaction ends.
func (s *Store) ClaimGroup(ctx context.Context, app, creator, clientID string, id int64) (chat.GroupClaim, error) {
	type claimPO struct {
		ConversationID int64 `db:"conversation_id"`
		Disbanded      bool  `db:"disbanded"`
	}
	po, err := s.db.Get[claimPO](ctx, `
		INSERT INTO client_groups (app_id, creator_id, client_group_id, conversation_id) VALUES (@app, @u, @client, @id)
		ON CONFLICT (app_id, creator_id, client_group_id) DO UPDATE SET conversation_id = client_groups.conversation_id
		RETURNING conversation_id, disbanded_at IS NOT NULL AS disbanded`,
		cask.Args{"app": app, "u": creator, "client": clientID, "id": id})
	return chat.GroupClaim{ConversationID: po.ConversationID, Disbanded: po.Disbanded}, err
}

func (s *Store) DeleteGroupClaimsBefore(ctx context.Context, t time.Time) (int64, error) {
	result, err := s.db.Exec(ctx, "DELETE FROM client_groups WHERE disbanded_at < @t", cask.Args{"t": t})
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

type memberPO struct {
	ConversationID int64        `db:"conversation_id"`
	UserID         string       `db:"user_id"`
	App            string       `db:"app_id"`
	Role           int16        `db:"role"`
	ReadSeq        int64        `db:"read_seq"`
	ReadCount      int64        `db:"read_count"`
	JoinSeq        int64        `db:"join_seq"`
	Muted          bool         `db:"muted"`
	Hidden         bool         `db:"hidden"`
	JoinedAt       time.Time    `db:"joined_at"`
	SilencedUntil  sql.NullTime `db:"silenced_until"`
	ClearedThrough int64        `db:"cleared_through"`
	PinnedAt       sql.NullTime `db:"pinned_at"`
	MarkedUnread   bool         `db:"marked_unread"`
}

var memberNames = []string{"conversation_id", "user_id", "app_id", "role", "read_seq", "read_count", "join_seq", "muted", "hidden", "joined_at", "silenced_until", "cleared_through", "pinned_at", "marked_unread"}

var memberColumns = columns("m", "", memberNames)

func (po memberPO) domain() chat.Membership {
	m := chat.Membership{
		ConversationID: po.ConversationID, App: po.App, UserID: po.UserID, Role: chat.Enum[chat.Role](po.Role),
		ReadSeq: po.ReadSeq, ReadCount: po.ReadCount, JoinSeq: po.JoinSeq, Muted: po.Muted, Hidden: po.Hidden,
		JoinedAt: po.JoinedAt.UTC(), SilencedUntil: po.SilencedUntil.Time.UTC(), ClearedThrough: po.ClearedThrough,
		MarkedUnread: po.MarkedUnread,
	}
	if !po.SilencedUntil.Valid {
		m.SilencedUntil = time.Time{}
	}
	if po.PinnedAt.Valid {
		m.PinnedAt = po.PinnedAt.Time.UTC()
	}
	return m
}

func members(pos []memberPO) []chat.Membership {
	out := make([]chat.Membership, len(pos))
	for i, po := range pos {
		out[i] = po.domain()
	}
	return out
}

func (s *Store) Member(ctx context.Context, conversation int64, user string) (chat.Membership, error) {
	po, err := s.db.Get[memberPO](ctx, "SELECT "+memberColumns+" FROM members m WHERE m.conversation_id = @c AND m.user_id = @u",
		cask.Args{"c": conversation, "u": user})
	if errors.Is(err, cask.ErrNotFound) {
		return chat.Membership{}, chat.ErrNotMember
	}
	return po.domain(), err
}

func (s *Store) Members(ctx context.Context, conversation int64) ([]chat.Membership, error) {
	pos, err := s.db.List[memberPO](ctx, "SELECT "+memberColumns+" FROM members m WHERE m.conversation_id = @c ORDER BY m.joined_at, m.user_id",
		cask.Args{"c": conversation})
	return members(pos), err
}

func (s *Store) Managers(ctx context.Context, conversation int64) ([]chat.Membership, error) {
	pos, err := s.db.List[memberPO](ctx, "SELECT "+memberColumns+" FROM members m WHERE m.conversation_id = @c AND m.role IN (@roles) ORDER BY m.joined_at, m.user_id",
		cask.Args{"c": conversation, "roles": []int16{int16(chat.Owner), int16(chat.Admin)}})
	return members(pos), err
}

func (s *Store) CountMembers(ctx context.Context, conversation int64, users []string) (int, error) {
	return s.db.Get[int](ctx, "SELECT count(*) FROM members WHERE conversation_id = @c AND user_id IN (@users)",
		cask.Args{"c": conversation, "users": users})
}

func (s *Store) MemberPage(ctx context.Context, conversation int64, after chats.MemberPosition, limit int) ([]chat.Membership, error) {
	query := "SELECT " + memberColumns + " FROM members m WHERE m.conversation_id = @c"
	args := cask.Args{"c": conversation, "limit": limit}
	if after.UserID != "" {
		// Not in one query with an OR, whose generic plan would read all
		// the members before the page.
		query += " AND (m.joined_at, m.user_id) > (@joined, @after)"
		args["joined"], args["after"] = after.JoinedAt, after.UserID
	}
	pos, err := s.db.List[memberPO](ctx, query+" ORDER BY m.joined_at, m.user_id LIMIT @limit", args)
	return members(pos), err
}

func (s *Store) InsertMembers(ctx context.Context, list []chat.Membership) error {
	return insertRows(ctx, s.db, "members (conversation_id, user_id, app_id, role, read_seq, read_count, join_seq, muted, hidden, joined_at)", list,
		func(m chat.Membership) []any {
			return []any{m.ConversationID, m.UserID, m.App, int16(m.Role), m.ReadSeq, m.ReadCount, m.JoinSeq, m.Muted, m.Hidden, m.JoinedAt}
		})
}

// rowsPerInsert bounds the rows of one INSERT, well within PostgreSQL's
// 65,535 parameters of a statement.
const rowsPerInsert = 500

// insertRows inserts the rows of list into table, a table and its
// columns, with one multi-row INSERT per rowsPerInsert rows: each row's
// values are in the order of the columns.
func insertRows[T any](ctx context.Context, db *cask.DB, table string, list []T, row func(T) []any) error {
	for chunk := range slices.Chunk(list, rowsPerInsert) {
		var b strings.Builder
		b.WriteString("INSERT INTO " + table + " VALUES ")
		args := cask.Args{}
		for i, item := range chunk {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteByte('(')
			for j, v := range row(item) {
				if j > 0 {
					b.WriteString(", ")
				}
				name := "r" + strconv.Itoa(i) + "_" + strconv.Itoa(j)
				b.WriteString("@" + name)
				args[name] = v
			}
			b.WriteByte(')')
		}
		if _, err := db.Exec(ctx, b.String(), args); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) UpdateMember(ctx context.Context, m chat.Membership) error {
	_, err := s.db.Exec(ctx, `UPDATE members SET role = @role, muted = @muted, hidden = @hidden
		WHERE conversation_id = @c AND user_id = @u`, cask.Args{
		"c": m.ConversationID, "u": m.UserID, "role": int16(m.Role), "muted": m.Muted, "hidden": m.Hidden,
	})
	return err
}

func (s *Store) SetSilence(ctx context.Context, conversation int64, user string, until time.Time) error {
	_, err := s.db.Exec(ctx, "UPDATE members SET silenced_until = @until WHERE conversation_id = @c AND user_id = @u",
		cask.Args{"c": conversation, "u": user, "until": sql.NullTime{Time: until, Valid: !until.IsZero()}})
	return err
}

func (s *Store) MoveRead(ctx context.Context, conversation int64, user string, seq, count int64) (bool, error) {
	result, err := s.db.Exec(ctx, `
		UPDATE members SET read_seq = @seq, read_count = @count
		WHERE conversation_id = @c AND user_id = @u AND read_seq < @seq`,
		cask.Args{"c": conversation, "u": user, "seq": seq, "count": count})
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func (s *Store) MoveCleared(ctx context.Context, conversation int64, user string, through int64) (bool, error) {
	result, err := s.db.Exec(ctx, `
		UPDATE members SET cleared_through = @through
		WHERE conversation_id = @c AND user_id = @u AND cleared_through < @through`,
		cask.Args{"c": conversation, "u": user, "through": through})
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func (s *Store) SetPinned(ctx context.Context, conversation int64, user string, pinned bool) (time.Time, bool, error) {
	set, cond := "now()", "pinned_at IS NULL"
	if !pinned {
		set, cond = "NULL", "pinned_at IS NOT NULL"
	}
	at, err := s.db.Get[sql.NullTime](ctx, `UPDATE members SET pinned_at = `+set+`
		WHERE conversation_id = @c AND user_id = @u AND `+cond+` RETURNING pinned_at`,
		cask.Args{"c": conversation, "u": user})
	if errors.Is(err, cask.ErrNotFound) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return at.Time.UTC(), true, nil
}

func (s *Store) SetMarkedUnread(ctx context.Context, conversation int64, user string, marked bool) (bool, error) {
	result, err := s.db.Exec(ctx, `
		UPDATE members SET marked_unread = @marked
		WHERE conversation_id = @c AND user_id = @u AND marked_unread <> @marked`,
		cask.Args{"c": conversation, "u": user, "marked": marked})
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func (s *Store) DeleteMember(ctx context.Context, conversation int64, user string) error {
	_, err := s.db.Exec(ctx, "DELETE FROM members WHERE conversation_id = @c AND user_id = @u", cask.Args{"c": conversation, "u": user})
	return err
}

func (s *Store) Unhide(ctx context.Context, conversation int64) error {
	_, err := s.db.Exec(ctx, "UPDATE members SET hidden = false WHERE conversation_id = @c AND hidden", cask.Args{"c": conversation})
	return err
}

func (s *Store) Views(ctx context.Context, app, user string, order chats.ListOrder, filter *chats.AttributeFilter, after *chats.ViewPosition, limit int) ([]chat.View, error) {
	args := cask.Args{"app": app, "u": user, "limit": limit, "after": after != nil, "at": time.Time{}, "id": int64(0), "pinned": false, "pin": time.Time{},
		"filtered": filter != nil, "key": "", "value": ""}
	if filter != nil {
		args["key"], args["value"] = filter.Key, filter.Value
	}
	if after != nil {
		args["at"], args["id"] = after.UpdatedAt, after.ID
		args["pinned"], args["pin"] = !after.PinnedAt.IsZero(), after.PinnedAt
	}
	// Unpinned conversations sort as pinned at -infinity, after every pin.
	where, by := "(c.updated_at, c.id) < (@at, @id)", "c.updated_at DESC, c.id DESC"
	if order == chats.PinnedFirst {
		where = `(coalesce(m.pinned_at, '-infinity'), c.updated_at, c.id) <
			(CASE WHEN @pinned THEN @pin::timestamptz ELSE '-infinity'::timestamptz END, @at, @id)`
		by = "coalesce(m.pinned_at, '-infinity') DESC, " + by
	}
	type row struct {
		C conversationPO `db:"c"`
		M memberPO       `db:"m"`
	}
	rows, err := s.db.List[row](ctx, `
		SELECT `+columns("c", "c__", conversationNames)+`, `+columns("m", "m__", memberNames)+`
		FROM members m JOIN conversations c ON c.id = m.conversation_id
		WHERE m.app_id = @app AND m.user_id = @u AND NOT m.hidden AND (NOT @after OR `+where+`)
			AND (NOT @filtered OR c.attributes->>@key::TEXT = @value::TEXT)
		ORDER BY `+by+` LIMIT @limit`, args)
	views := make([]chat.View, len(rows))
	for i, r := range rows {
		views[i] = chat.View{Conversation: r.C.domain(), Member: r.M.domain()}
	}
	return views, err
}

func (s *Store) ConversationIDs(ctx context.Context, app, user string) ([]int64, error) {
	return s.db.List[int64](ctx, "SELECT conversation_id FROM members WHERE app_id = @app AND user_id = @u ORDER BY conversation_id",
		cask.Args{"app": app, "u": user})
}

// badge is what a member's conversation adds to their badge: its unread
// messages, or one when it has none and the member marked it unread.
const badge = "greatest(c.msg_count - m.read_count, m.marked_unread::INT, 0)"

func (s *Store) Badge(ctx context.Context, app, user string) (int64, error) {
	return s.db.Get[int64](ctx, `
		SELECT coalesce(sum(`+badge+`), 0)::BIGINT
		FROM members m JOIN conversations c ON c.id = m.conversation_id
		WHERE m.app_id = @app AND m.user_id = @u AND NOT m.muted`, cask.Args{"app": app, "u": user})
}

func (s *Store) Activity(ctx context.Context, app, user string, since, until time.Time, after *chats.ViewPosition, limit int) ([]chat.Conversation, error) {
	args := cask.Args{"app": app, "u": user, "since": since, "until": until, "limit": limit, "after": after != nil, "at": time.Time{}, "id": int64(0)}
	if after != nil {
		args["at"], args["id"] = after.UpdatedAt, after.ID
	}
	pos, err := s.db.List[conversationPO](ctx, `
		SELECT `+conversationColumns+`
		FROM members m JOIN conversations c ON c.id = m.conversation_id
		WHERE m.app_id = @app AND m.user_id = @u AND c.updated_at > @since AND c.updated_at <= @until
			AND (NOT @after OR (c.updated_at, c.id) > (@at, @id))
		ORDER BY c.updated_at, c.id LIMIT @limit`, args)
	out := make([]chat.Conversation, len(pos))
	for i, po := range pos {
		out[i] = po.domain()
	}
	return out, err
}

// Badges reads the Badge of each of a group of recipients.
func (s *Store) Badges(ctx context.Context, app string, users []string) (map[string]int64, error) {
	type row struct {
		User  string `db:"user_id"`
		Count int64  `db:"badge"`
	}
	badges := make(map[string]int64, len(users))
	for len(users) > 0 {
		n := min(1000, len(users))
		rows, err := s.db.List[row](ctx, `SELECT m.user_id,sum(`+badge+`)::BIGINT AS badge
 FROM members m JOIN conversations c ON c.id=m.conversation_id
 WHERE m.app_id=@app AND m.user_id IN (@users) AND NOT m.muted GROUP BY m.user_id`, cask.Args{"app": app, "users": users[:n]})
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			badges[r.User] = r.Count
		}
		users = users[n:]
	}
	return badges, nil
}
