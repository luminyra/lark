package chats

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/luminyra/lark/internal/domain/chat"
)

// Page sizes of Sync, for each of its two lists.
const (
	defaultSync = 200
	maxSync     = 500
)

// cursor is where a device's sync stands. Clients see it only encoded,
// as an opaque string.
//
// Log is the seq of the last change of the user's log the device has.
// Since is the database time up to which it has seen the activity of its
// conversations. A pass over many active conversations takes several
// calls; while one runs, Pass is the time it reads up to and After the
// last conversation it returned, by UpdatedAt and ID.
type cursor struct {
	Log     int64 `json:"l"`
	Since   int64 `json:"s"`
	Pass    int64 `json:"p,omitempty"`
	AfterAt int64 `json:"a,omitempty"`
	AfterID int64 `json:"i,omitempty"`
}

// cursorVersion starts every encoded cursor, so that a later format can
// tell old ones apart.
const cursorVersion = "1."

func (c cursor) encode() (string, error) {
	token, err := encodeToken(c)
	if err != nil {
		return "", err
	}
	return cursorVersion + token, nil
}

func decodeCursor(s string) (cursor, error) {
	body, ok := strings.CutPrefix(s, cursorVersion)
	data, err := base64.RawURLEncoding.DecodeString(body)
	var c cursor
	if !ok || err != nil || json.Unmarshal(data, &c) != nil || c.Log < 0 || c.Since <= 0 {
		return cursor{}, chat.ErrInvalidCursor
	}
	return c, nil
}

// SyncResult is what changed for a user since a cursor.
type SyncResult struct {
	// Changes are entries of the user's change log, in order.
	Changes []chat.Change
	// Conversations are the user's conversations updated since the cursor,
	// with their MaxSeq: the device pulls each from its last seq.
	Conversations []chat.Conversation
	Cursor        string
	// HasMore asks for another call at once with Cursor.
	HasMore bool
}

// Sync returns what changed for the caller since cursor, which an empty
// string places at the present: a new device syncs once with "" to get a
// cursor, then lists its conversations, then syncs from the cursor.
//
// The result holds the caller's change log after the cursor, and the
// conversations whose UpdatedAt lies after the cursor's time less
// SyncMargin, which also returns those whose writes committed late,
// together with how far their messages go. Nothing is ever a full
// snapshot. A cursor older than SyncRetention fails with
// chat.ErrCursorExpired, since the log may have lost entries since.
func (s *Service) Sync(ctx context.Context, caller Caller, encoded string, limit int) (SyncResult, error) {
	if limit < 0 {
		return SyncResult{}, chat.Invalid("limit", "limit must not be negative")
	}
	limit = min(limit, maxSync)
	if limit == 0 {
		limit = defaultSync
	}
	now, err := s.o.Store.Now(ctx)
	if err != nil {
		return SyncResult{}, err
	}
	if encoded == "" {
		head, err := s.o.Store.LastChange(ctx, caller.App, caller.User)
		if err != nil {
			return SyncResult{}, err
		}
		token, err := cursor{Log: head, Since: now.UnixMicro()}.encode()
		return SyncResult{Cursor: token}, err
	}
	c, err := decodeCursor(encoded)
	if err != nil {
		return SyncResult{}, err
	}
	since := time.UnixMicro(c.Since).UTC()
	if now.Sub(since) > s.o.SyncRetention {
		return SyncResult{}, chat.ErrCursorExpired
	}
	var result SyncResult
	next := c
	if result.Changes, err = s.o.Store.Changes(ctx, caller.App, caller.User, c.Log, limit+1); err != nil {
		return SyncResult{}, err
	}
	if len(result.Changes) > limit {
		result.Changes, result.HasMore = result.Changes[:limit], true
	}
	if n := len(result.Changes); n > 0 {
		next.Log = result.Changes[n-1].Seq
	}

	until := now
	var after *ViewPosition
	if c.Pass != 0 {
		until = time.UnixMicro(c.Pass).UTC()
		after = &ViewPosition{UpdatedAt: time.UnixMicro(c.AfterAt).UTC(), ID: c.AfterID}
	}
	active, err := s.o.Store.Activity(ctx, caller.App, caller.User, since.Add(-s.o.SyncMargin), until, after, limit+1)
	if err != nil {
		return SyncResult{}, err
	}
	if len(active) > limit {
		active = active[:limit]
		last := active[limit-1]
		next.Pass, next.AfterAt, next.AfterID = until.UnixMicro(), last.UpdatedAt.UnixMicro(), last.ID
		result.HasMore = true
	} else {
		next.Since, next.Pass, next.AfterAt, next.AfterID = until.UnixMicro(), 0, 0, 0
	}
	result.Conversations = active
	result.Cursor, err = next.encode()
	return result, err
}

// userMarkRetention is how long a deleted user stays marked, so that an
// event of theirs from before does not record them again. It is longer than
// ward's stream keeps events by default, 7 days.
const userMarkRetention = 30 * 24 * time.Hour

// Housekeep deletes the change log entries older than SyncRetention, the
// streams that ended longer than Streams.Retention ago, the client IDs of
// groups disbanded longer than GroupIDRetention ago, the copies of messages
// in the reports settled longer than Reports.CopyRetention ago, the counts of
// uploads of days gone by, and the marks of users deleted long ago.
func (s *Service) Housekeep(ctx context.Context) error {
	now, err := s.o.Store.Now(ctx)
	if err != nil {
		return err
	}
	n, err := s.o.Store.DeleteChangesBefore(ctx, now.Add(-s.o.SyncRetention))
	if n > 0 {
		s.o.Logger.InfoContext(ctx, "deleted old changes", slog.Int64("count", n))
	}
	if err != nil {
		return err
	}
	n, err = s.o.Store.DeleteStreamsBefore(ctx, now.Add(-s.o.Streams.Retention))
	if n > 0 {
		s.o.Logger.InfoContext(ctx, "deleted ended streams", slog.Int64("count", n))
	}
	if err != nil {
		return err
	}
	if _, err = s.o.Store.DeleteGroupClaimsBefore(ctx, now.Add(-s.o.GroupIDRetention)); err != nil {
		return err
	}
	for _, app := range s.o.Apps.IDs() {
		n, err = s.o.Store.DeleteReportCopiesBefore(ctx, app, now.Add(-s.app(app).Reports.CopyRetention))
		if n > 0 {
			s.o.Logger.InfoContext(ctx, "deleted the messages of settled reports", slog.String("app", app), slog.Int64("count", n))
		}
		if err != nil {
			return err
		}
	}
	if _, err = s.o.Store.DeleteUploadQuotasBefore(ctx, now.Add(-24*time.Hour)); err != nil {
		return err
	}
	if err = s.o.Store.DeleteUploadClaims(ctx); err != nil {
		return err
	}
	_, err = s.o.Store.DeleteUserMarksBefore(ctx, now.Add(-userMarkRetention))
	return err
}
