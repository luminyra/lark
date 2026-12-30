package persistence

import (
	"context"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
)

func day(t time.Time) string { return t.UTC().Format(time.DateOnly) }

// AdmitUpload counts in one statement, so that uploads at once cannot exceed the
// quota together. A replica whose clock is behind at midnight counts on the later
// day.
func (s *Store) AdmitUpload(ctx context.Context, app, user string, size int64, quota chats.UploadQuota, now time.Time) error {
	if quota.Bytes > 0 && size > quota.Bytes {
		return chat.ErrUploadQuota
	}
	return s.db.Tx(ctx, func(ctx context.Context) error {
		if err := s.served(ctx, app); err != nil {
			return err
		}
		result, err := s.db.Exec(ctx, `
			INSERT INTO upload_quotas AS q (app_id, user_id, day, uploads, bytes) VALUES (@app, @u, @day::date, 1, @size)
			ON CONFLICT (app_id, user_id) DO UPDATE SET day = greatest(q.day, excluded.day),
				uploads = CASE WHEN q.day >= excluded.day THEN q.uploads ELSE 0 END + 1,
				bytes = CASE WHEN q.day >= excluded.day THEN q.bytes ELSE 0 END + excluded.bytes
			WHERE q.day < excluded.day OR (@max_uploads = 0 OR q.uploads < @max_uploads) AND (@max_bytes = 0 OR q.bytes <= @max_bytes - excluded.bytes)`,
			cask.Args{"app": app, "u": user, "day": day(now), "size": size, "max_uploads": quota.Uploads, "max_bytes": quota.Bytes})
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n > 0 {
			return err
		}
		return chat.ErrUploadQuota
	})
}

// DeleteUploadQuotasBefore deletes the counts of the days before that of t.
func (s *Store) DeleteUploadQuotasBefore(ctx context.Context, t time.Time) (int64, error) {
	result, err := s.db.Exec(ctx, "DELETE FROM upload_quotas WHERE day < @day::date", cask.Args{"day": day(t)})
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// ClaimUpload claims the copying of an uploaded file for a time, unless another
// claim of it lasts, and reports whether it did.
func (s *Store) ClaimUpload(ctx context.Context, key string, d time.Duration) (bool, error) {
	result, err := s.db.Exec(ctx, `
		INSERT INTO upload_claims AS c (object_key, expires_at) VALUES (@key, now() + @ms * interval '1 millisecond')
		ON CONFLICT (object_key) DO UPDATE SET expires_at = excluded.expires_at WHERE c.expires_at <= now()`,
		cask.Args{"key": key, "ms": d.Milliseconds()})
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

// ReleaseUpload ends a claim.
func (s *Store) ReleaseUpload(ctx context.Context, key string) error {
	_, err := s.db.Exec(ctx, "DELETE FROM upload_claims WHERE object_key = @key", cask.Args{"key": key})
	return err
}

// DeleteUploadClaims deletes the claims that ended.
func (s *Store) DeleteUploadClaims(ctx context.Context) error {
	_, err := s.db.Exec(ctx, "DELETE FROM upload_claims WHERE expires_at <= now()")
	return err
}
