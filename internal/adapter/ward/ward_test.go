package ward

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestClient(t *testing.T) {
	var unregistered map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v1/users/u1/pushTargets":
			_, _ = w.Write([]byte(`{"pushTargets":[{"sessionId":"s","provider":"fcm","token":"t"}]}`))
		case "/v1/users/gone/pushTargets":
			http.NotFound(w, r)
		case "/v1/users/bad/pushTargets":
			_, _ = w.Write([]byte(`{`))
		case "/v1/users:unregisterPushToken":
			_ = json.NewDecoder(r.Body).Decode(&unregistered)
		default:
			http.Error(w, "boom", http.StatusInternalServerError)
		}
	}))
	defer srv.Close()
	c := &Client{URL: srv.URL + "/", Keys: map[string]string{"app": "sk", "wrong": "nope"}}
	ctx := t.Context()
	targets, err := c.PushTargets(ctx, "app", "u1")
	if err != nil || len(targets) != 1 || targets[0].Token != "t" {
		t.Fatalf("targets %v, %v", targets, err)
	}
	if targets, err := c.PushTargets(ctx, "app", "gone"); err != nil || targets != nil {
		t.Fatalf("gone user: %v, %v", targets, err)
	}
	if _, err := c.PushTargets(ctx, "app", "bad"); err == nil {
		t.Error("bad JSON accepted")
	}
	var status *StatusError
	if _, err := c.PushTargets(ctx, "app", "other"); !errors.As(err, &status) || status.Status != 500 || status.Error() == "" {
		t.Errorf("server error: %v", err)
	}
	if _, err := c.PushTargets(ctx, "wrong", "u1"); !errors.As(err, &status) || status.Status != 401 {
		t.Errorf("wrong key: %v", err)
	}
	if _, err := c.PushTargets(ctx, "none", "u1"); !errors.Is(err, ErrNoKey) {
		t.Errorf("no key: %v", err)
	}
	if err := c.Unregister(ctx, "app", "fcm", "t"); err != nil || unregistered["token"] != "t" {
		t.Errorf("unregister: %v, %v", unregistered, err)
	}
	down := &Client{URL: "http://127.0.0.1:1", Keys: map[string]string{"app": "sk"}, HTTP: &http.Client{Timeout: time.Second}}
	if _, err := down.PushTargets(ctx, "app", "u"); err == nil {
		t.Error("unreachable ward")
	}
	if _, err := (&Client{URL: "::", Keys: map[string]string{"app": "sk"}}).PushTargets(ctx, "app", "u"); err == nil {
		t.Error("bad URL")
	}
}

type source struct {
	calls int
	err   error
}

func (s *source) PushTargets(_ context.Context, _, user string) ([]Target, error) {
	s.calls++
	return []Target{{Token: user}}, s.err
}

func TestTargets(t *testing.T) {
	src := &source{}
	targets, err := NewTargets(src, 10, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer targets.Close()
	var announced []string
	targets.Announce = func(app, user string) { announced = append(announced, app+"/"+user) }
	ctx := t.Context()
	for range 2 {
		if got, err := targets.Get(ctx, "app", "u"); err != nil || got[0].Token != "u" {
			t.Fatalf("get: %v, %v", got, err)
		}
	}
	if src.calls != 1 {
		t.Fatalf("loaded %d times", src.calls)
	}
	targets.Forget(ctx, "app", "u")
	if _, err := targets.Get(ctx, "app", "u"); err != nil || src.calls != 2 || len(announced) != 1 {
		t.Fatalf("after forgetting: %d calls, %v", src.calls, announced)
	}
	src.err = errors.New("down")
	if _, err := targets.Get(ctx, "app", "v"); err == nil {
		t.Error("load failure hidden")
	}
	if _, err := NewTargets(src, 0, 0); err == nil {
		t.Error("zero capacity accepted")
	}
}
