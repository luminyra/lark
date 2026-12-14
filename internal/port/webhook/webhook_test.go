package webhook

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/hail"
)

type users struct {
	calls []string
	err   error
}

func (u *users) UserChanged(_ context.Context, app, user, name string) error {
	u.calls = append(u.calls, "changed "+app+" "+user+" "+name)
	return u.err
}

func (u *users) UserDeleted(_ context.Context, app, user string) error {
	u.calls = append(u.calls, "deleted "+app+" "+user)
	return u.err
}

func (u *users) SessionEnded(_ context.Context, app, user string) {
	u.calls = append(u.calls, "ended "+app+" "+user)
}

func (u *users) PushTokensChanged(_ context.Context, app, user string) {
	u.calls = append(u.calls, "tokens "+app+" "+user)
}

func TestHandler(t *testing.T) {
	secret := hail.NewSecret()
	u := &users{}
	h := &Handler{Users: u, Secrets: map[string][]hail.Secret{"app": {secret}}}
	post := func(body string, sign bool) int {
		r := httptest.NewRequest(http.MethodPost, "/hooks/ward", strings.NewReader(body))
		if sign {
			hail.SetHeaders(r.Header, "msg_1", time.Now(), []byte(body), secret)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for body, want := range map[string]int{
		`{"type":"user.created","data":{"appId":"app","user":{"userId":"u1","username":"ux"}}}`:                            204,
		`{"type":"user.updated","data":{"appId":"app","user":{"userId":"u2","name":"Name"}}}`:                              204,
		`{"type":"user.updated","data":{"appId":"app","user":{"userId":"u3","displayName":"D"}}}`:                          204,
		`{"type":"user.updated","data":{"appId":"app","user":{}}}`:                                                         204,
		`{"type":"user.deleted","data":{"appId":"app","userId":"u4"}}`:                                                     204,
		`{"type":"user.deleted","data":{"appId":"app"}}`:                                                                   204,
		`{"type":"session.ended","data":{"appId":"app","userId":"u5"}}`:                                                    204,
		`{"type":"session.ended","data":{"appId":"other","userId":"u5"}}`:                                                  401,
		`{"type":"session.push_tokens_changed","data":{"appId":"app","userId":"u6","sessionId":"s6","providers":["fcm"]}}`: 204,
		`{"type":"session.push_tokens_changed","data":{"appId":"app"}}`:                                                    204,
		`{"type":"session.created","data":{"appId":"app","userId":"u7"}}`:                                                  204,
		`{"type":"session.ended","data":{}}`:                                                                               401,
		`not json`:                                                                                                         401,
	} {
		if got := post(body, true); got != want {
			t.Errorf("%s: %d, want %d", body, got, want)
		}
	}
	want := []string{"changed app u1 ux", "changed app u2 Name", "changed app u3 D", "deleted app u4", "ended app u5", "tokens app u6"}
	slices.Sort(u.calls)
	slices.Sort(want)
	if !slices.Equal(u.calls, want) {
		t.Errorf("calls %v", u.calls)
	}
	if got := post(`{"type":"user.deleted","data":{"appId":"app","userId":"u4"}}`, false); got != 401 {
		t.Errorf("unsigned: %d", got)
	}
	u.err = errors.New("down")
	if got := post(`{"type":"user.deleted","data":{"appId":"app","userId":"u4"}}`, true); got != 503 {
		t.Errorf("failure: %d", got)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/hooks/ward", nil))
	if w.Code != 405 {
		t.Errorf("GET: %d", w.Code)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/hooks/ward", strings.NewReader(strings.Repeat("x", maxBody+1))))
	if w.Code != 413 {
		t.Errorf("large body: %d", w.Code)
	}
	if (&Handler{}).logger() == nil {
		t.Error("no logger")
	}
}
