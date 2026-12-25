// Package console reads what the operators of lark see in its web console:
// groups and their members, reports, counts, one user, and the audit log.
//
// Nothing here can read what a message says, and nothing tells who talks to
// whom directly: Store has no method for either, so no query of an operator
// can come upon it. The messages of a report are read by the command
// chats.OpenReport, which records who did, and what operators change goes
// through the commands of the package chats too.
package console

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/wake"
)

// Apps are the apps that lark serves, as chats.Apps, those that are turned off
// among them.
type Apps interface {
	App(id string) chats.App
	Has(id string) bool
}

// Store reads for the console. Each of its lists is of one page, from an
// index in its order or with few rows to sort, and each count ends at a
// limit.
type Store interface {
	// Groups reads the groups that q finds, the newest first.
	Groups(ctx context.Context, q GroupQuery) ([]chat.Conversation, error)
	// Group reads a group of app, or fails with chat.ErrNotFound, as for a
	// direct conversation.
	Group(ctx context.Context, app string, id int64) (chat.Conversation, error)
	// SilencedMembers counts the members of a group who are silenced now.
	SilencedMembers(ctx context.Context, conversation int64) (int, error)
	// MemberPage reads members in the order they joined, after a position.
	MemberPage(ctx context.Context, conversation int64, after chats.MemberPosition, limit int) ([]chat.Membership, error)
	// CountGroups counts the groups of app, up to limit.
	CountGroups(ctx context.Context, app string, limit int) (int, error)

	// Reports reads the reports that q finds, in its order, without their
	// notes.
	Reports(ctx context.Context, q ReportQuery) ([]chat.Report, error)
	// Report reads a report of app without its note, or fails with
	// chat.ErrReportNotFound.
	Report(ctx context.Context, app string, id int64) (chat.Report, error)
	// CountReports counts the reports that q finds, up to its Limit.
	CountReports(ctx context.Context, q ReportQuery) (int, error)

	// UserGroups reads the groups that a user is in, the newest first,
	// before a conversation unless that is 0.
	UserGroups(ctx context.Context, app, user string, before int64, limit int) ([]Standing, error)
	// Silences reads the user's silences in force, those that end last
	// first.
	Silences(ctx context.Context, app, user string, limit int) ([]Standing, error)
	// CountConversations counts the groups and the direct conversations that
	// a user is in, each up to limit.
	CountConversations(ctx context.Context, app, user string, limit int) (groups, direct int, err error)
	// Names reads the display names of those of users that have one.
	Names(ctx context.Context, app string, users []string) (map[string]string, error)

	// MessageDays reads how many messages app's members sent on each day from
	// since on that has any, and until when they are counted, zero until the counting
	// first caught up.
	MessageDays(ctx context.Context, app string, since time.Time) (map[time.Time]int64, time.Time, error)
	// CountMessages counts up to limit messages that were not counted yet
	// into the days they were sent, from the ID first on and below until,
	// which is the first ID of the time at. It returns how many it did, 0
	// also while another replica counts, and forgets the days before keep.
	CountMessages(ctx context.Context, first, until int64, at, keep time.Time, limit int) (int, error)
}

// Audit reads the audit log; *wake.Recorder is one.
type Audit interface {
	Query(ctx context.Context, q wake.Query) (wake.Page, error)
}

// Service answers the operators' queries.
type Service struct {
	Store Store
	Audit Audit
	Apps  Apps
	// FirstID returns the least ID that a message sent at a time or later has.
	FirstID func(time.Time) int64
	// Margin is how long after it was sent a message is counted, so that its
	// transaction has ended.
	Margin time.Duration
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

const (
	defaultPage = 50
	maxPage     = 100
	// maxCount is where counts end.
	maxCount = 10_000
	// overviewDays is how many days an overview goes back, today included.
	overviewDays = 30
	// maxSilences bounds the silences of a User.
	maxSilences = 100
)

// Count is a number counted up to a limit.
type Count struct {
	Value int
	// More says that there are more than Value.
	More bool
}

// counted returns the Count of n things, counted up to maxCount+1.
func counted(n int) Count { return Count{Value: min(n, maxCount), More: n > maxCount} }

// known returns chat.ErrAppNotFound for an app that lark does not serve.
func (s *Service) known(app string) error {
	if !s.Apps.Has(app) {
		return chat.ErrAppNotFound
	}
	return nil
}

// pageSize returns the size of a page that a request asks for.
func pageSize(size int) (int, error) {
	switch {
	case size < 0:
		return 0, chat.Invalid("page_size", "page_size must not be negative")
	case size == 0:
		return defaultPage, nil
	}
	return min(size, maxPage), nil
}

// position is a place in a list ordered by ID, the highest first, or with Up
// the lowest first.
type position struct {
	ID int64 `json:"i"`
	Up bool  `json:"u,omitempty"`
}

func encodeToken(v any) string {
	data, _ := json.Marshal(v) //nolint:errchkjson // positions of numbers, times and strings, which always encode
	return base64.RawURLEncoding.EncodeToString(data)
}

func decodeToken(token string, v any) error {
	data, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || json.Unmarshal(data, v) != nil {
		return chat.Invalid("page_token", "page_token is invalid")
	}
	return nil
}

// before returns the ID that the page of token comes before, 0 for the first
// page.
func before(token string) (int64, error) { return past(token, false) }

// past returns the ID that the page of token comes after, in a list that goes
// up or down, 0 for the first page.
func past(token string, up bool) (int64, error) {
	if token == "" {
		return 0, nil
	}
	var p position
	if err := decodeToken(token, &p); err != nil {
		return 0, err
	}
	if p.ID <= 0 || p.Up != up {
		return 0, chat.Invalid("page_token", "page_token is invalid")
	}
	return p.ID, nil
}

// page cuts list, which was read with one item more than size, and returns
// the token of the next page, or "" after the last.
func page[T any](list []T, size int, id func(T) int64) ([]T, string) {
	if len(list) <= size {
		return list, ""
	}
	return list[:size], encodeToken(position{ID: id(list[size-1])})
}

// checkUsers validates the user IDs of filters, by field; an empty one does
// not filter.
func checkUsers(fields map[string]string) error {
	for field, id := range fields {
		if id != "" {
			if err := chat.CheckUser(field, id); err != nil {
				return err
			}
		}
	}
	return nil
}

// GroupState filters groups by who may speak.
type GroupState int8

const (
	AnyGroup      GroupState = 0
	OpenGroup     GroupState = 1
	SilencedGroup GroupState = 2
)

// GroupQuery asks for a page of groups. Empty fields do not filter.
type GroupQuery struct {
	App string
	// NamePrefix is how the name begins, in upper or lower case.
	NamePrefix string
	Owner      string
	Member     string
	State      GroupState
	// Before, unless 0, finds only groups with a lower ID.
	Before int64
	Limit  int
}

// Groups returns a page of the groups that q finds, and the token of the
// next.
func (s *Service) Groups(ctx context.Context, q GroupQuery, size int, token string) ([]chat.Conversation, string, error) {
	if err := s.known(q.App); err != nil {
		return nil, "", err
	}
	size, err := pageSize(size)
	if err != nil {
		return nil, "", err
	}
	if err := checkUsers(map[string]string{"owner_id": q.Owner, "member_id": q.Member}); err != nil {
		return nil, "", err
	}
	q.NamePrefix = strings.TrimLeft(q.NamePrefix, " ")
	if len(q.NamePrefix) > chat.MaxNameBytes || strings.ContainsRune(q.NamePrefix, 0) {
		return nil, "", chat.Invalid("name_prefix", "name_prefix must be at most 200 bytes of text")
	}
	if q.State < AnyGroup || q.State > SilencedGroup {
		return nil, "", chat.Invalid("state", "state is unknown")
	}
	if q.Before, err = before(token); err != nil {
		return nil, "", err
	}
	q.Limit = size + 1
	list, err := s.Store.Groups(ctx, q)
	if err != nil {
		return nil, "", err
	}
	list, next := page(list, size, func(c chat.Conversation) int64 { return c.ID })
	return list, next, nil
}

// Group is a group with its counts.
type Group struct {
	Conversation chat.Conversation
	Silenced     int
	OpenReports  Count
}

// Group returns a group of app.
func (s *Service) Group(ctx context.Context, app string, id int64) (Group, error) {
	c, err := s.group(ctx, app, id)
	if err != nil {
		return Group{}, err
	}
	out := Group{Conversation: c}
	if out.Silenced, err = s.Store.SilencedMembers(ctx, id); err != nil {
		return Group{}, err
	}
	out.OpenReports, err = s.countReports(ctx, ReportQuery{App: app, Conversation: id, State: chat.ReportOpen})
	return out, err
}

func (s *Service) group(ctx context.Context, app string, id int64) (chat.Conversation, error) {
	if err := s.known(app); err != nil {
		return chat.Conversation{}, err
	}
	return s.Store.Group(ctx, app, id)
}

// Members returns a page of a group's members in the order they joined, and
// the token of the next.
func (s *Service) Members(ctx context.Context, app string, id int64, size int, token string) ([]chat.Membership, string, error) {
	size, err := pageSize(size)
	if err != nil {
		return nil, "", err
	}
	var after chats.MemberPosition
	if token != "" {
		if err := decodeToken(token, &after); err != nil {
			return nil, "", err
		}
		if after.UserID == "" || after.JoinedAt.IsZero() {
			return nil, "", chat.Invalid("page_token", "page_token is invalid")
		}
	}
	if _, err := s.group(ctx, app, id); err != nil {
		return nil, "", err
	}
	list, err := s.Store.MemberPage(ctx, id, after, size+1)
	if err != nil || len(list) <= size {
		return list, "", err
	}
	last := list[size-1]
	return list[:size], encodeToken(chats.MemberPosition{JoinedAt: last.JoinedAt, UserID: last.UserID}), nil
}

// ReportQuery asks for a page of reports. Empty fields do not filter.
type ReportQuery struct {
	App          string
	State        chat.ReportState
	Kind         string
	Reported     string
	Reporter     string
	Conversation int64
	// OldestFirst lists the reports from the oldest, not from the newest.
	OldestFirst bool
	// Past, unless 0, finds only reports that come after this ID in the
	// order: with a lower ID, or a higher one from the oldest.
	Past  int64
	Limit int
}

// Reports returns a page of the reports that q finds, and the token of the
// next.
func (s *Service) Reports(ctx context.Context, q ReportQuery, size int, token string) ([]chat.Report, string, error) {
	if err := s.known(q.App); err != nil {
		return nil, "", err
	}
	size, err := pageSize(size)
	if err != nil {
		return nil, "", err
	}
	if err := checkUsers(map[string]string{"reported_user_id": q.Reported, "reporter_id": q.Reporter}); err != nil {
		return nil, "", err
	}
	switch {
	case q.State < 0 || q.State > chat.ReportUpheld:
		return nil, "", chat.Invalid("state", "state is unknown")
	case q.Kind != "" && !chat.ValidReportKind(q.Kind):
		return nil, "", chat.Invalid("kind", "kind must be a kind of report")
	case q.Conversation < 0:
		return nil, "", chat.Invalid("conversation_id", "conversation_id must not be negative")
	}
	if q.Past, err = past(token, q.OldestFirst); err != nil {
		return nil, "", err
	}
	q.Limit = size + 1
	list, err := s.Store.Reports(ctx, q)
	if err != nil || len(list) <= size {
		return list, "", err
	}
	return list[:size], encodeToken(position{ID: list[size-1].ID, Up: q.OldestFirst}), nil
}

// Report returns a report of app.
func (s *Service) Report(ctx context.Context, app string, id int64) (chat.Report, error) {
	if err := s.known(app); err != nil {
		return chat.Report{}, err
	}
	return s.Store.Report(ctx, app, id)
}

// Readable reports whether r's messages can be read still, and until when,
// zero while r is open.
func (s *Service) Readable(r chat.Report) (bool, time.Time) {
	keep := s.Apps.App(r.App).Reports.CopyRetention
	if !r.Readable(keep, s.now()) {
		return false, time.Time{}
	}
	if r.SettledAt.IsZero() {
		return true, time.Time{}
	}
	return true, r.SettledAt.Add(keep)
}

func (s *Service) countReports(ctx context.Context, q ReportQuery) (Count, error) {
	q.Limit = maxCount + 1
	n, err := s.Store.CountReports(ctx, q)
	return counted(n), err
}

// Standing is a user in a group.
type Standing struct {
	Conversation chat.Conversation
	Member       chat.Membership
}

// User is a user of an app as operators see them.
type User struct {
	ID, Name       string
	Groups, Direct Count
	// Silences are those in force, that end last first.
	Silences                          []Standing
	Against, OpenAgainst, ReportsMade Count
}

// User returns what lark knows of a user of app. A user whom lark has never
// seen has nothing.
func (s *Service) User(ctx context.Context, app, user string) (User, error) {
	if err := s.known(app); err != nil {
		return User{}, err
	}
	if err := chat.CheckUser("user_id", user); err != nil {
		return User{}, err
	}
	out := User{ID: user}
	groups, direct, err := s.Store.CountConversations(ctx, app, user, maxCount+1)
	if err != nil {
		return User{}, err
	}
	out.Groups, out.Direct = counted(groups), counted(direct)
	if out.Silences, err = s.Store.Silences(ctx, app, user, maxSilences); err != nil {
		return User{}, err
	}
	for _, c := range []struct {
		to *Count
		q  ReportQuery
	}{
		{&out.Against, ReportQuery{App: app, Reported: user}},
		{&out.OpenAgainst, ReportQuery{App: app, Reported: user, State: chat.ReportOpen}},
		{&out.ReportsMade, ReportQuery{App: app, Reporter: user}},
	} {
		if *c.to, err = s.countReports(ctx, c.q); err != nil {
			return User{}, err
		}
	}
	names, err := s.Store.Names(ctx, app, []string{user})
	out.Name = names[user]
	return out, err
}

// UserGroups returns a page of the groups that a user of app is in, the
// newest group first, and the token of the next.
func (s *Service) UserGroups(ctx context.Context, app, user string, size int, token string) ([]Standing, string, error) {
	if err := s.known(app); err != nil {
		return nil, "", err
	}
	if err := chat.CheckUser("user_id", user); err != nil {
		return nil, "", err
	}
	size, err := pageSize(size)
	if err != nil {
		return nil, "", err
	}
	from, err := before(token)
	if err != nil {
		return nil, "", err
	}
	list, err := s.Store.UserGroups(ctx, app, user, from, size+1)
	if err != nil {
		return nil, "", err
	}
	list, next := page(list, size, func(x Standing) int64 { return x.Conversation.ID })
	return list, next, nil
}

// Names returns the display names of those of users of app that have one.
func (s *Service) Names(ctx context.Context, app string, users []string) (map[string]string, error) {
	users = slices.DeleteFunc(slices.Compact(slices.Sorted(slices.Values(users))), func(u string) bool { return u == "" })
	if len(users) == 0 {
		return nil, nil
	}
	return s.Store.Names(ctx, app, users)
}

// Day is how many messages the members of an app sent in a day.
type Day struct {
	Day      time.Time
	Messages int64
}

// Overview counts what there is in an app.
type Overview struct {
	Groups, OpenReports Count
	// Days are the last days, the oldest first and today last.
	Days []Day
	// CountedUntil is until when Days has every message; zero until the
	// counting first caught up.
	CountedUntil time.Time
}

// Overview returns the overview of app.
func (s *Service) Overview(ctx context.Context, app string) (Overview, error) {
	if err := s.known(app); err != nil {
		return Overview{}, err
	}
	n, err := s.Store.CountGroups(ctx, app, maxCount+1)
	if err != nil {
		return Overview{}, err
	}
	out := Overview{Groups: counted(n)}
	if out.OpenReports, err = s.countReports(ctx, ReportQuery{App: app, State: chat.ReportOpen}); err != nil {
		return Overview{}, err
	}
	first := s.firstDay()
	days, until, err := s.Store.MessageDays(ctx, app, first)
	if err != nil {
		return Overview{}, err
	}
	out.CountedUntil = until
	for i := range overviewDays {
		day := first.AddDate(0, 0, i)
		out.Days = append(out.Days, Day{Day: day, Messages: days[day]})
	}
	return out, nil
}

// firstDay is the first day of an overview.
func (s *Service) firstDay() time.Time {
	return s.now().Truncate(24*time.Hour).AddDate(0, 0, 1-overviewDays)
}

// CountMessages counts the messages of every app that were sent since it last
// ran, or in the days of an overview, into their days, a batch in a
// transaction at a time. Each message is read once, by its ID, however often
// overviews are asked for, and sending one does not wait for it. A group
// disbanded within Margin of a message takes it out of the count.
func (s *Service) CountMessages(ctx context.Context) error {
	const batch = 5000
	first := s.firstDay()
	at := s.now().Add(-s.Margin).Truncate(time.Millisecond)
	for {
		n, err := s.Store.CountMessages(ctx, s.FirstID(first), s.FirstID(at), at, first, batch)
		if err != nil || n < batch {
			return err
		}
	}
}

// AuditEvents returns a page of the audit log that q finds, the newest first.
func (s *Service) AuditEvents(ctx context.Context, q wake.Query) (wake.Page, error) {
	if q.Stream != "" {
		if err := s.known(q.Stream); err != nil {
			return wake.Page{}, err
		}
	}
	if q.ResourceType == "" && q.ResourceID != "" {
		return wake.Page{}, chat.Invalid("resource_type", "resource_type is required with resource_id")
	}
	var err error
	if q.Limit, err = pageSize(q.Limit); err != nil {
		return wake.Page{}, err
	}
	return s.Audit.Query(ctx, q)
}
