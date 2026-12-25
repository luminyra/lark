package ward_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/luminyra/lark/internal/adapter/ward"
	"github.com/luminyra/lark/internal/adapter/ward/wardtest"
	"github.com/luminyra/trans/rpc"
)

var errLost = errors.New("lost")

func TestClient(t *testing.T) {
	fake := wardtest.Start(t, map[string]string{"sk_app": "app"})
	fake.Set("app", "u1", wardtest.Target{SessionID: "s", Provider: "apns", Token: "t", Environment: "sandbox"})
	fake.Missing("app", "gone")
	keys := map[string]string{"app": "sk_app", "wrong": "sk_wrong"}
	c, err := ward.Dial(fake.Addr, true, rpc.ClientOptions{}, func(app string) (string, error) {
		if app == "lost" {
			return "", errLost
		}
		return keys[app], nil
	}, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	}()
	ctx := t.Context()
	targets, err := c.PushTargets(ctx, "app", "u1")
	if err != nil || len(targets) != 1 || targets[0].Token != "t" || targets[0].Environment != "sandbox" || targets[0].SessionID != "s" {
		t.Fatalf("targets %v, %v", targets, err)
	}
	if targets, err := c.PushTargets(ctx, "app", "gone"); err != nil || targets != nil {
		t.Fatalf("gone user: %v, %v", targets, err)
	}
	if _, err := c.PushTargets(ctx, "wrong", "u1"); err == nil {
		t.Error("a wrong key passed")
	}
	if targets, err := c.PushTargets(ctx, "none", "u1"); err != nil || targets != nil {
		t.Errorf("an app without a key: %v, %v", targets, err)
	}
	if _, err := c.PushTargets(ctx, "lost", "u1"); !errors.Is(err, errLost) {
		t.Errorf("a key that cannot be read: %v", err)
	}
	// A key that is replaced is used at once.
	keys["wrong"] = "sk_app"
	if targets, err := c.PushTargets(ctx, "wrong", "u1"); err != nil || len(targets) != 1 {
		t.Errorf("a new key: %v, %v", targets, err)
	}
	if err := c.Unregister(ctx, "app", "fcm", "tok"); err != nil {
		t.Fatal(err)
	}
	if got := fake.Unregistered(); !slices.Equal(got, []string{"app/fcm:tok"}) {
		t.Errorf("unregistered %v", got)
	}
	if fake.Reads("app", "u1") != 2 {
		t.Error("reads not counted")
	}
	// One that only reads cannot unregister, and does not try.
	keys["app"] = "rk_app"
	if err := c.Unregister(ctx, "app", "fcm", "other"); err != nil || len(fake.Unregistered()) != 1 {
		t.Errorf("with a key that only reads: %v, %v", err, fake.Unregistered())
	}
}

func TestClientWithoutWard(t *testing.T) {
	c, err := ward.Dial("", false, rpc.ClientOptions{}, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if targets, err := c.PushTargets(t.Context(), "app", "u"); err != nil || targets != nil {
		t.Fatal(targets, err)
	}
	if c.Unregister(t.Context(), "app", "fcm", "t") != nil || c.Close() != nil {
		t.Fatal("a client without ward failed")
	}
}

type source struct{ calls int }

func (s *source) PushTargets(_ context.Context, _, user string) ([]ward.Target, error) {
	s.calls++
	if user == "bad" {
		return nil, errors.New("down")
	}
	return []ward.Target{{SessionID: "s", Provider: "fcm", Token: user}}, nil
}

func TestTargets(t *testing.T) {
	src := &source{}
	targets, err := ward.NewTargets(src, 10, time.Hour, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := targets.Close(); err != nil {
			t.Error(err)
		}
	}()
	ctx := t.Context()
	for range 2 {
		if got, err := targets.Get(ctx, "app", "u"); err != nil || len(got) != 1 {
			t.Fatal(got, err)
		}
	}
	if src.calls != 1 || targets.Len() != 1 || targets.Cost() != 0 || targets.Stats().Hits != 1 {
		t.Fatalf("calls %d, len %d", src.calls, targets.Len())
	}
	targets.Forget(ctx, "app", "u")
	if _, err := targets.Get(ctx, "app", "u"); err != nil || src.calls != 2 {
		t.Fatal("not read again after Forget")
	}
	if _, err := targets.Get(ctx, "app", "bad"); err == nil {
		t.Fatal("error lost")
	}
	if _, err := ward.NewTargets(src, 0, 0, nil); err == nil {
		t.Fatal("invalid cache accepted")
	}
}
