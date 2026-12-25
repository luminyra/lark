package persistence

import (
	"context"
	"errors"
	"hash/fnv"
	"strconv"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/lark/internal/domain/chat"
)

type accessPO struct {
	App       string    `db:"app_id"`
	Key       string    `db:"direct_key"`
	Allowed   bool      `db:"allowed"`
	Revision  int64     `db:"revision"`
	UpdatedAt time.Time `db:"updated_at"`
}

// pairLock is the key of the advisory lock of a pair of users of an app:
// a 64-bit FNV-1a hash of the app and the pair's key, each with its length,
// so that no two (app, key) pairs encode alike. Two pairs may share a hash
// and then take turns needlessly; decisions are always read by their full
// primary key.
func pairLock(app, key string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(strconv.Itoa(len(app)) + ":" + app + "|" + key))
	return int64(h.Sum64()) //nolint:gosec // a lock key, not a size: any bit pattern will do.
}

func (s *Store) DirectAccess(ctx context.Context, app, key string) (*chat.DirectAccess, error) {
	po, err := s.db.Get[accessPO](ctx, "SELECT "+accessColumns+" FROM direct_access WHERE app_id = @app AND direct_key = @key",
		cask.Args{"app": app, "key": key})
	if errors.Is(err, cask.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	a := po.domain()
	return &a, nil
}

func (po accessPO) domain() chat.DirectAccess {
	return chat.DirectAccess{App: po.App, Key: po.Key, Allowed: po.Allowed, Revision: po.Revision, UpdatedAt: po.UpdatedAt.UTC()}
}

const accessColumns = "app_id, direct_key, allowed, revision, updated_at"

// LockPair takes the pair's transaction-scoped advisory lock, which exists
// whether or not the pair has a decision or a conversation, and then reads
// the decision.
func (s *Store) LockPair(ctx context.Context, app, key string) (*chat.DirectAccess, error) {
	if _, err := s.db.Exec(ctx, "SELECT pg_advisory_xact_lock(@lock)", cask.Args{"lock": pairLock(app, key)}); err != nil {
		return nil, err
	}
	return s.DirectAccess(ctx, app, key)
}

func (s *Store) PutDirectAccess(ctx context.Context, a chat.DirectAccess) (chat.DirectAccess, error) {
	if err := s.served(ctx, a.App); err != nil {
		return a, err
	}
	po, err := s.db.Get[accessPO](ctx, `
		INSERT INTO direct_access (app_id, direct_key, allowed, revision, updated_at) VALUES (@app, @key, @allowed, @revision, now())
		ON CONFLICT (app_id, direct_key) DO UPDATE SET allowed = excluded.allowed, revision = excluded.revision, updated_at = excluded.updated_at
		RETURNING `+accessColumns, cask.Args{"app": a.App, "key": a.Key, "allowed": a.Allowed, "revision": a.Revision})
	return po.domain(), err
}
