package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/luminyra/conf/stored"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/application/settings"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/ward/sdk/go/apps"
)

// Settings implements settings.Store.
type Settings struct{ *Store }

var _ settings.Store = Settings{}

// Settings keeps what operators set up.
func (s *Store) Settings() Settings { return Settings{s} }

// Touch implements settings.Store.
func (s Settings) Touch(ctx context.Context) (int64, error) {
	return value[int64](ctx, s.Store, "UPDATE settings_revision SET revision = revision + 1 RETURNING revision")
}

// Revision implements settings.Store.
func (s Settings) Revision(ctx context.Context) (int64, error) {
	return value[int64](ctx, s.Store, "SELECT revision FROM settings_revision")
}

// Everything implements settings.Store.
func (s Settings) Everything(ctx context.Context, known map[string]string) (settings.Everything, error) {
	var out settings.Everything
	digests, err := encoded("{}", known, len(known))
	if err != nil {
		return out, err
	}
	err = s.db.TxWith(ctx, sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}, func(ctx context.Context) error {
		var err error
		if out.Apps, err = s.Apps(ctx); err != nil {
			return err
		}
		if out.Keys, err = rows(ctx, s.Store, scanKey, "SELECT "+keyColumns+" FROM app_keys"); err != nil {
			return err
		}
		if out.Push, err = rows(ctx, s.Store, scanPush, "SELECT "+pushColumns+" FROM app_push"); err != nil {
			return err
		}
		out.Filters, err = rows(ctx, s.Store, scanFilter, `SELECT app_id, mode, CASE WHEN $1::jsonb->>app_id = digest THEN '' ELSE words END, digest, revision, updated_at
			FROM (SELECT *, `+wordsDigest+` AS digest FROM app_filters) f`, digests)
		return err
	})
	return out, err
}

// rulesJSON is the settings column of apps.
type rulesJSON struct {
	RestrictedDirectAccess bool `json:"restricted_direct_access,omitempty"`
	DirectReceipts         bool `json:"direct_read_receipts,omitempty"`
	GroupReceipts          bool `json:"group_read_receipts,omitempty"`
	AdminAdditions         bool `json:"admin_additions,omitempty"`
	MembersCanAdd          bool `json:"members_can_add,omitempty"`
	MembersCanMentionAll   bool `json:"members_can_mention_all,omitempty"`
	MaxGroupMembers        int  `json:"max_group_members"`
	// GroupRates is missing from an app of before there were any.
	GroupRates *groupRatesJSON `json:"group_rates"`
	// Limits has those alone that the app sets for itself.
	Limits              limitsJSON    `json:"limits,omitzero"`
	StrictMentions      bool          `json:"strict_mentions,omitempty"`
	RecallWindow        int64         `json:"recall_window_seconds"`
	EditWindow          int64         `json:"edit_window_seconds"`
	ModeratorsRecall    bool          `json:"moderators_recall,omitempty"`
	Reactions           reactionsJSON `json:"reactions"`
	Reports             bool          `json:"reports,omitempty"`
	ReportKinds         []string      `json:"report_kinds,omitempty"`
	ReportCopyRetention int64         `json:"report_copy_retention_seconds"`
	HidePreviews        bool          `json:"hide_previews,omitempty"`
}

type groupRatesJSON struct {
	Created int `json:"created"`
	Added   int `json:"added"`
}

type limitsJSON struct {
	Send         *rateJSON `json:"send_rate,omitempty"`
	Typing       *rateJSON `json:"typing_rate,omitempty"`
	Search       *rateJSON `json:"search_rate,omitempty"`
	Report       *rateJSON `json:"report_rate,omitempty"`
	DailyUploads *int64    `json:"daily_uploads,omitempty"`
	DailyBytes   *int64    `json:"daily_upload_bytes,omitempty"`
	MaxMentions  *int      `json:"max_mentions,omitempty"`
}

type rateJSON struct {
	Max    int   `json:"max"`
	Window int64 `json:"window_seconds"`
}

func (x *rateJSON) rate() *chats.Rate {
	if x == nil {
		return nil
	}
	return &chats.Rate{Max: x.Max, Window: seconds(x.Window)}
}

func rateOf(r *chats.Rate) *rateJSON {
	if r == nil {
		return nil
	}
	return &rateJSON{Max: r.Max, Window: int64(r.Window / time.Second)}
}

type reactionsJSON struct {
	Enabled    bool `json:"enabled,omitempty"`
	MaxPerUser int  `json:"max_per_user"`
	MaxEmojis  int  `json:"max_emojis"`
}

func (x rulesJSON) rules() chats.Rules {
	r := chats.Rules{
		DirectReceipts: x.DirectReceipts, GroupReceipts: x.GroupReceipts, AdminAdditions: x.AdminAdditions,
		Groups:         chat.GroupRules{MaxMembers: x.MaxGroupMembers, MembersCanAdd: x.MembersCanAdd, MembersCanMentionAll: x.MembersCanMentionAll},
		StrictMentions: x.StrictMentions, RecallWindow: seconds(x.RecallWindow), EditWindow: seconds(x.EditWindow), ModeratorsRecall: x.ModeratorsRecall,
		Reactions: chats.ReactionRules{
			Enabled: x.Reactions.Enabled, ReactionLimits: chat.ReactionLimits{MaxPerUser: x.Reactions.MaxPerUser, MaxEmojis: x.Reactions.MaxEmojis},
		},
		Reports:      chats.ReportRules{Enabled: x.Reports, Kinds: x.ReportKinds, CopyRetention: seconds(x.ReportCopyRetention)},
		HidePreviews: x.HidePreviews,
	}
	r.Limits = chats.LimitRules{
		Send: x.Limits.Send.rate(), Typing: x.Limits.Typing.rate(), Search: x.Limits.Search.rate(), Report: x.Limits.Report.rate(),
		DailyUploads: x.Limits.DailyUploads, DailyBytes: x.Limits.DailyBytes, MaxMentions: x.Limits.MaxMentions,
	}
	r.GroupRates = settings.DefaultGroupRates
	if x.GroupRates != nil {
		r.GroupRates = chats.GroupRates(*x.GroupRates)
	}
	if x.RestrictedDirectAccess {
		r.DirectAccess = chat.AccessRestricted
	}
	return r
}

// seconds returns a time of n seconds, or a negative one, which no setting may
// be, when there is no such time.
func seconds(n int64) time.Duration {
	if n < 0 || n > math.MaxInt64/int64(time.Second) {
		return -1
	}
	return time.Duration(n) * time.Second
}

func encodedRules(r chats.Rules) (string, error) {
	raw, err := json.Marshal(rulesJSON{
		RestrictedDirectAccess: r.DirectAccess == chat.AccessRestricted, DirectReceipts: r.DirectReceipts, GroupReceipts: r.GroupReceipts,
		AdminAdditions: r.AdminAdditions, MembersCanAdd: r.Groups.MembersCanAdd, MembersCanMentionAll: r.Groups.MembersCanMentionAll,
		MaxGroupMembers: r.Groups.MaxMembers, GroupRates: new(groupRatesJSON(r.GroupRates)), StrictMentions: r.StrictMentions,
		RecallWindow: int64(r.RecallWindow / time.Second), EditWindow: int64(r.EditWindow / time.Second), ModeratorsRecall: r.ModeratorsRecall,
		Reactions: reactionsJSON{Enabled: r.Reactions.Enabled, MaxPerUser: r.Reactions.MaxPerUser, MaxEmojis: r.Reactions.MaxEmojis},
		Reports:   r.Reports.Enabled, ReportKinds: r.Reports.Kinds, ReportCopyRetention: int64(r.Reports.CopyRetention / time.Second),
		HidePreviews: r.HidePreviews,
		Limits: limitsJSON{
			Send: rateOf(r.Limits.Send), Typing: rateOf(r.Limits.Typing), Search: rateOf(r.Limits.Search), Report: rateOf(r.Limits.Report),
			DailyUploads: r.Limits.DailyUploads, DailyBytes: r.Limits.DailyBytes, MaxMentions: r.Limits.MaxMentions,
		},
	})
	return string(raw), err
}

const appColumns = "app_id, enabled, settings, ward_key, ward_key_hint, revision, created_at, updated_at"

// scanApp reads an app. What cannot be used of it is its Problem, and no error:
// the other apps go on.
func scanApp(r *sql.Rows) (settings.App, error) {
	var a settings.App
	var raw []byte
	if err := r.Scan(&a.ID, &a.Enabled, &raw, &a.WardKey, &a.WardKeyHint, &a.Revision, &a.CreateTime, &a.UpdateTime); err != nil {
		return a, err
	}
	a.CreateTime, a.UpdateTime = a.CreateTime.UTC(), a.UpdateTime.UTC()
	var x rulesJSON
	err := json.Unmarshal(raw, &x)
	if err == nil {
		err = settings.Check(x.rules())
	}
	if err != nil {
		a.Problem = fmt.Errorf("%w: %w", settings.ErrUnreadable, err)
		return a, nil
	}
	a.Rules = x.rules()
	return a, nil
}

// Apps implements settings.Store.
func (s Settings) Apps(ctx context.Context) ([]settings.App, error) {
	return rows(ctx, s.Store, scanApp, "SELECT "+appColumns+" FROM apps ORDER BY app_id")
}

// one returns the only row there may be, or missing.
func one[T any](found []T, err, missing error) (T, error) {
	if err == nil && len(found) > 0 {
		return found[0], nil
	}
	var none T
	if err == nil {
		err = missing
	}
	return none, err
}

// App implements settings.Store.
func (s Settings) App(ctx context.Context, id string) (settings.App, error) {
	found, err := rows(ctx, s.Store, scanApp, "SELECT "+appColumns+" FROM apps WHERE app_id = $1", id)
	return one(found, err, chat.ErrAppNotFound)
}

// AddApp implements settings.Store.
func (s Settings) AddApp(ctx context.Context, a settings.App) error {
	raw, err := encodedRules(a.Rules)
	if err != nil {
		return err
	}
	_, err = s.exec(ctx, "INSERT INTO apps ("+appColumns+") VALUES ($1, $2, $3::jsonb, $4, $5, $6, $7, $8)",
		a.ID, a.Enabled, raw, a.WardKey, a.WardKeyHint, a.Revision, a.CreateTime, a.UpdateTime)
	return err
}

// SaveApp implements settings.Store.
func (s Settings) SaveApp(ctx context.Context, a settings.App) error {
	raw, err := encodedRules(a.Rules)
	if err != nil {
		return err
	}
	_, err = s.exec(ctx, "UPDATE apps SET enabled = $2, settings = $3::jsonb, ward_key = $4, ward_key_hint = $5, revision = $6, updated_at = $7 WHERE app_id = $1",
		a.ID, a.Enabled, raw, a.WardKey, a.WardKeyHint, a.Revision, a.UpdateTime)
	return err
}

// Hold implements settings.Store.
func (s Settings) Hold(ctx context.Context, id string) (settings.App, error) {
	found, err := rows(ctx, s.Store, scanApp, "SELECT "+appColumns+" FROM apps WHERE app_id = $1 FOR UPDATE", id)
	return one(found, err, chat.ErrAppNotFound)
}

// DeleteApp implements settings.Store. Its keys, push settings and filter go
// with it.
func (s Settings) DeleteApp(ctx context.Context, id string) error {
	if _, err := s.exec(ctx, "DELETE FROM message_days WHERE app_id = $1", id); err != nil {
		return err
	}
	_, err := s.exec(ctx, "DELETE FROM apps WHERE app_id = $1", id)
	return err
}

// AppUsed implements settings.Store. Messages and members are in conversations.
// The names in users are none of the app's use: ward tells them of all its apps.
func (s Settings) AppUsed(ctx context.Context, id string) (bool, error) {
	return value[bool](ctx, s.Store, `SELECT EXISTS (SELECT 1 FROM conversations WHERE app_id = $1) OR EXISTS (SELECT 1 FROM client_groups WHERE app_id = $1)
		OR EXISTS (SELECT 1 FROM direct_access WHERE app_id = $1) OR EXISTS (SELECT 1 FROM reports WHERE app_id = $1)
		OR EXISTS (SELECT 1 FROM user_changes WHERE app_id = $1) OR EXISTS (SELECT 1 FROM user_logs WHERE app_id = $1)
		OR EXISTS (SELECT 1 FROM notification_settings WHERE app_id = $1)`, id)
}

// EmptyApp implements settings.Store. The messages go before their conversations,
// which would take all of theirs along at once, and the reactions and copies
// with what they are about. A stream goes with its conversation, and there are
// few of a conversation at a time.
func (s Settings) EmptyApp(ctx context.Context, id string, limit int) (int, error) {
	n, err := s.exec(ctx, `DELETE FROM messages WHERE ctid = ANY (ARRAY(SELECT m.ctid FROM conversations c JOIN messages m ON m.conversation_id = c.id
		WHERE c.app_id = $1 LIMIT $2))`, id, limit)
	if err != nil || n > 0 {
		return int(n), err
	}
	for _, table := range []string{
		"members", "conversations", "client_groups", "direct_access", "reports", "report_users", "user_changes", "user_logs", "users", "message_days", "upload_quotas", "notification_settings",
	} {
		//nolint:gosec // table is one of the constants above
		n, err := s.exec(ctx, "DELETE FROM "+table+" WHERE ctid = ANY (ARRAY(SELECT ctid FROM "+table+" WHERE app_id = $1 LIMIT $2))", id, limit)
		if err != nil || n > 0 {
			return int(n), err
		}
	}
	return 0, nil
}

const keyColumns = "id, app_id, name, digest, hint, created_at, created_by"

func scanKey(r *sql.Rows) (settings.Key, error) {
	var k settings.Key
	err := r.Scan(&k.ID, &k.App, &k.Name, &k.Digest, &k.Hint, &k.CreateTime, &k.CreatedBy)
	k.CreateTime = k.CreateTime.UTC()
	return k, err
}

// Keys implements settings.Store.
func (s Settings) Keys(ctx context.Context, app string) ([]settings.Key, error) {
	return rows(ctx, s.Store, scanKey, "SELECT "+keyColumns+" FROM app_keys WHERE app_id = $1 ORDER BY created_at, id", app)
}

// AddKey implements settings.Store.
func (s Settings) AddKey(ctx context.Context, k settings.Key) error {
	_, err := s.exec(ctx, "INSERT INTO app_keys ("+keyColumns+") VALUES ($1, $2, $3, $4, $5, $6, $7)", k.ID, k.App, k.Name, k.Digest, k.Hint, k.CreateTime, k.CreatedBy)
	return err
}

// DeleteKey implements settings.Store.
func (s Settings) DeleteKey(ctx context.Context, app, id string) (settings.Key, error) {
	found, err := rows(ctx, s.Store, scanKey, "DELETE FROM app_keys WHERE app_id = $1 AND id = $2 RETURNING "+keyColumns, app, id)
	return one(found, err, chat.ErrKeyNotFound)
}

const pushColumns = "app_id, enabled, settings, secrets, hints, revision, updated_at"

// scanPush reads push settings, with a Problem when they cannot be used.
func scanPush(r *sql.Rows) (settings.Push, error) {
	var w settings.Push
	var plain, hints []byte
	if err := r.Scan(&w.App, &w.Enabled, &plain, &w.Sealed, &hints, &w.Revision, &w.UpdateTime); err != nil {
		return w, err
	}
	w.UpdateTime = w.UpdateTime.UTC()
	if err := errors.Join(json.Unmarshal(plain, &w.Plain), json.Unmarshal(hints, &w.Hints)); err != nil {
		w.Problem = fmt.Errorf("%w: %w", settings.ErrUnreadable, err)
	}
	return w, nil
}

// Push implements settings.Store.
func (s Settings) Push(ctx context.Context, app string) (settings.Push, error) {
	found, err := rows(ctx, s.Store, scanPush, "SELECT "+pushColumns+" FROM app_push WHERE app_id = $1", app)
	return one(found, err, chat.ErrPushNotFound)
}

// PutPush implements settings.Store.
func (s Settings) PutPush(ctx context.Context, w settings.Push) error {
	plain, err := encoded("{}", w.Plain, len(w.Plain))
	if err != nil {
		return err
	}
	hints, err := encoded("{}", w.Hints, len(w.Hints))
	if err != nil {
		return err
	}
	_, err = s.exec(ctx, "INSERT INTO app_push ("+pushColumns+`) VALUES ($1, $2, $3::jsonb, $4, $5::jsonb, $6, $7)
		ON CONFLICT (app_id) DO UPDATE SET enabled = excluded.enabled, settings = excluded.settings, secrets = excluded.secrets, hints = excluded.hints,
			revision = excluded.revision, updated_at = excluded.updated_at`, w.App, w.Enabled, plain, w.Sealed, hints, w.Revision, w.UpdateTime)
	return err
}

// DeletePush implements settings.Store.
func (s Settings) DeletePush(ctx context.Context, app string) error {
	_, err := s.exec(ctx, "DELETE FROM app_push WHERE app_id = $1", app)
	return err
}

// wordsDigest tells one list of words from another.
const wordsDigest = "encode(sha256(convert_to(words, 'UTF8')), 'hex')"

func scanFilter(r *sql.Rows) (settings.Filter, error) {
	var f settings.Filter
	err := r.Scan(&f.App, &f.Mode, &f.Words, &f.Digest, &f.Revision, &f.UpdateTime)
	f.UpdateTime = f.UpdateTime.UTC()
	return f, err
}

// Filter implements settings.Store.
func (s Settings) Filter(ctx context.Context, app string) (settings.Filter, error) {
	found, err := rows(ctx, s.Store, scanFilter, "SELECT app_id, mode, words, "+wordsDigest+", revision, updated_at FROM app_filters WHERE app_id = $1", app)
	return one(found, err, chat.ErrAppNotFound)
}

// PutFilter implements settings.Store.
func (s Settings) PutFilter(ctx context.Context, f settings.Filter) error {
	_, err := s.exec(ctx, `INSERT INTO app_filters (app_id, mode, words, revision, updated_at) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (app_id) DO UPDATE SET mode = excluded.mode, words = excluded.words, revision = excluded.revision, updated_at = excluded.updated_at`,
		f.App, string(f.Mode), f.Words, f.Revision, f.UpdateTime)
	return err
}

// Reseal seals every secret again that was not sealed with the current key, so
// that the keys before it can go. It returns how many it sealed again, and how
// many it could not open. Those stay as they are.
func (s Settings) Reseal(ctx context.Context, keys stored.Resealer) (sealed, lost int, err error) {
	again := func(old stored.Values, binding, stmt, app string) error {
		text, stale, err := old.Reseal(keys, binding)
		switch {
		case err != nil:
			lost++     // which the caller reports; the others go on.
			return nil //nolint:nilerr // see above.
		case !stale:
			return nil
		}
		// Only over what was read: somebody may have saved another meanwhile.
		n, err := s.exec(ctx, stmt, app, old.Sealed, text)
		sealed += int(n)
		return err
	}
	list, err := s.Apps(ctx)
	if err != nil {
		return 0, 0, err
	}
	for _, a := range list {
		if err := again(stored.Values{Sealed: a.WardKey}, apps.WardKeyBinding(a.ID), "UPDATE apps SET ward_key = $3 WHERE app_id = $1 AND ward_key = $2", a.ID); err != nil {
			return sealed, lost, err
		}
	}
	pushes, err := rows(ctx, s.Store, scanPush, "SELECT "+pushColumns+" FROM app_push")
	if err != nil {
		return sealed, lost, err
	}
	for _, w := range pushes {
		if err := again(w.Values, w.Binding(), "UPDATE app_push SET secrets = $3 WHERE app_id = $1 AND secrets = $2", w.App); err != nil {
			return sealed, lost, err
		}
	}
	return sealed, lost, nil
}

// rows runs a query and scans what it finds.
func rows[T any](ctx context.Context, s *Store, scan func(*sql.Rows) (T, error), stmt string, args ...any) ([]T, error) {
	found, err := s.db.Conn(ctx).QueryContext(ctx, stmt, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = found.Close() }()
	var out []T
	for found.Next() {
		v, err := scan(found)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, found.Err()
}

// value reads the only column of the only row.
func value[T any](ctx context.Context, s *Store, stmt string, args ...any) (T, error) {
	var v T
	err := s.db.Conn(ctx).QueryRowContext(ctx, stmt, args...).Scan(&v)
	return v, err
}

// exec runs a statement and returns how many rows it changed.
func (s *Store) exec(ctx context.Context, stmt string, args ...any) (int64, error) {
	res, err := s.db.Conn(ctx).ExecContext(ctx, stmt, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// encoded returns the JSONB of a map, empty for one without entries.
func encoded(empty string, v any, length int) (string, error) {
	if length == 0 {
		return empty, nil
	}
	raw, err := json.Marshal(v)
	return string(raw), err
}

// served keeps an app from being deleted until the transaction of ctx ends, and
// fails with chat.ErrAppGone when it was. What begins to keep something of an app
// calls it: a replica that has not heard yet that an app is gone would keep what
// nobody ever deletes.
func (s *Store) served(ctx context.Context, app string) error {
	_, err := value[int](ctx, s, "SELECT 1 FROM apps WHERE app_id = $1 FOR KEY SHARE", app)
	if errors.Is(err, sql.ErrNoRows) {
		return chat.ErrAppGone
	}
	return err
}
