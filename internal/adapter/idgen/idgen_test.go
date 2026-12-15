//go:build integration

package idgen

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/lark/internal/adapter/persistence/dbtest"
)

func TestLeases(t *testing.T) {
	db := dbtest.DB(t)
	ctx := t.Context()
	leases := Leases{DB: db, TTL: 300 * time.Millisecond}
	a, err := leases.Source(ctx)(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	b, err := leases.Source(ctx)(ctx, 1)
	if err != nil || a.Node == b.Node {
		t.Fatalf("nodes %d and %d, %v", a.Node, b.Node, err)
	}
	if _, err := leases.Source(ctx)(ctx, 1); !errors.Is(err, ErrNoNode) {
		t.Fatalf("a third lease of two nodes: %v", err)
	}
	// Leases are renewed while they last.
	time.Sleep(500 * time.Millisecond)
	select {
	case <-a.Done:
		t.Fatal("lease a lapsed")
	default:
	}
	if err := b.Release(ctx); err != nil {
		t.Fatal(err)
	}
	c, err := leases.Source(ctx)(ctx, 1)
	if err != nil || c.Node != b.Node {
		t.Fatalf("the released node again: %d, %v", c.Node, err)
	}
	// A lease taken over ends.
	if _, err := db.Exec(ctx, "UPDATE id_nodes SET owner = 'thief' WHERE node = @n", cask.Args{"n": c.Node}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-c.Done:
	case <-time.After(2 * time.Second):
		t.Fatal("a stolen lease did not end")
	}
	// A lease whose context ends, ends.
	short, cancel := context.WithCancel(ctx)
	d, err := (Leases{DB: db, TTL: 300 * time.Millisecond}).Source(short)(ctx, 7)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case <-d.Done:
	case <-time.After(2 * time.Second):
		t.Fatal("a canceled lease did not end")
	}
	_ = a.Release(ctx)
	if (Leases{}).ttl() != time.Minute || (Leases{}).logger() == nil {
		t.Error("defaults")
	}
}

func TestNeverReviveExpiredLease(t *testing.T) {
	db := dbtest.DB(t)
	ctx := t.Context()
	l, err := (Leases{DB: db, TTL: 300 * time.Millisecond}).Source(ctx)(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release(ctx)
	if _, err := db.Exec(ctx, "UPDATE id_nodes SET expires=now() WHERE node=@node", cask.Args{"node": l.Node}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-l.Done:
	case <-time.After(time.Second):
		t.Error("renewed expired lease")
	}
}
