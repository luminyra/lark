package socket

import (
	"errors"
	"testing"

	"github.com/luminyra/dove"
	"github.com/luminyra/errs"
)

func TestRefusals(t *testing.T) {
	h := &Handler{Apps: []string{"app"}}
	headers := func(kv ...string) map[string]string {
		m := map[string]string{HeaderApp: "app", HeaderUser: "u", HeaderMethod: "1"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	for name, tc := range map[string]struct {
		headers map[string]string
		payload []byte
		code    string
	}{
		"other app":      {headers(HeaderApp, "x"), nil, "LARK_UNKNOWN_APP"},
		"no user":        {headers(HeaderUser, ""), nil, "LARK_BAD_PAYLOAD"},
		"no method":      {headers(HeaderMethod, ""), nil, "LARK_UNKNOWN_COMMAND"},
		"unknown method": {headers(HeaderMethod, "99"), nil, "LARK_UNKNOWN_COMMAND"},
		"bad payload":    {headers(), []byte{0xff, 0xff}, "LARK_BAD_PAYLOAD"},
		"bad sync":       {headers(HeaderMethod, "4"), []byte{0xff}, "LARK_BAD_PAYLOAD"},
		"bad pull":       {headers(HeaderMethod, "5"), []byte{0xff}, "LARK_BAD_PAYLOAD"},
		"bad mark read":  {headers(HeaderMethod, "2"), []byte{0xff}, "LARK_BAD_PAYLOAD"},
		"bad typing":     {headers(HeaderMethod, "3"), []byte{0xff}, "LARK_BAD_PAYLOAD"},
		"bad recall":     {headers(HeaderMethod, "6"), []byte{0xff}, "LARK_BAD_PAYLOAD"},
		"bad edit":       {headers(HeaderMethod, "7"), []byte{0xff}, "LARK_BAD_PAYLOAD"},
	} {
		_, err := h.Reply(t.Context(), dove.Message{Headers: tc.headers, Payload: tc.payload})
		if code, _ := errs.Code.Outer(err); code != tc.code {
			t.Errorf("%s: %v, want %s", name, err, tc.code)
		}
		if !errors.Is(err, ErrUnknownApp) && !errors.Is(err, ErrUnknownCommand) && !errors.Is(err, ErrBadPayload) {
			t.Errorf("%s: %v is not a socket error", name, err)
		}
	}
}
