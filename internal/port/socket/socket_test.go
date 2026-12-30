package socket

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/luminyra/dove"
	"github.com/luminyra/errs"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/seal/pass"
	ward "github.com/luminyra/ward/sdk/go"
	"github.com/luminyra/ward/sdk/go/apps"
)

// served serves one app, and has another whose settings cannot be used.
type served struct{}

func (served) Serve(app string) error {
	switch app {
	case "app":
		return nil
	case "broken":
		return chat.ErrAppUnusable
	}
	return chat.ErrAppNotFound
}

func TestRefusals(t *testing.T) {
	h := &Handler{Apps: served{}}
	headers := func(kv ...string) map[string]string {
		m := map[string]string{pass.HeaderApp: "app", pass.HeaderSubject: "u", "Pier-Command": "65537"}
		for i := 0; i < len(kv); i += 2 {
			if kv[i+1] == "" {
				delete(m, kv[i])
				continue
			}
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	for name, tc := range map[string]struct {
		headers map[string]string
		payload []byte
		code    string
	}{
		"other app":              {headers(pass.HeaderApp, "x"), nil, "LARK_UNKNOWN_APP"},
		"broken app":             {headers(pass.HeaderApp, "broken"), nil, "LARK_APP_UNUSABLE"},
		"no user":                {headers(pass.HeaderSubject, ""), nil, "LARK_UNAUTHENTICATED"},
		"bad identity":           {headers(pass.HeaderSubject, " u"), nil, "LARK_UNAUTHENTICATED"},
		"no command":             {headers("Pier-Command", ""), nil, "LARK_UNKNOWN_COMMAND"},
		"unknown method":         {headers("Pier-Command", "65636"), nil, "LARK_UNKNOWN_COMMAND"},
		"bad payload":            {headers(), []byte{0xff, 0xff}, "LARK_BAD_PAYLOAD"},
		"bad sync":               {headers("Pier-Command", "65540"), []byte{0xff}, "LARK_BAD_PAYLOAD"},
		"bad pull":               {headers("Pier-Command", "65541"), []byte{0xff}, "LARK_BAD_PAYLOAD"},
		"bad mark read":          {headers("Pier-Command", "65538"), []byte{0xff}, "LARK_BAD_PAYLOAD"},
		"bad typing":             {headers("Pier-Command", "65539"), []byte{0xff}, "LARK_BAD_PAYLOAD"},
		"bad recall":             {headers("Pier-Command", "65542"), []byte{0xff}, "LARK_BAD_PAYLOAD"},
		"bad edit":               {headers("Pier-Command", "65543"), []byte{0xff}, "LARK_BAD_PAYLOAD"},
		"bad create direct":      {headers("Pier-Command", "65544"), []byte{0xff}, "LARK_BAD_PAYLOAD"},
		"bad create group":       {headers("Pier-Command", "65545"), []byte{0xff}, "LARK_BAD_PAYLOAD"},
		"bad get conversation":   {headers("Pier-Command", "65546"), []byte{0xff}, "LARK_BAD_PAYLOAD"},
		"bad list conversations": {headers("Pier-Command", "65547"), []byte{0xff}, "LARK_BAD_PAYLOAD"},
		"bad update group":       {headers("Pier-Command", "65548"), []byte{0xff}, "LARK_BAD_PAYLOAD"},
		"bad disband":            {headers("Pier-Command", "65549"), []byte{0xff}, "LARK_BAD_PAYLOAD"},
		"bad hide":               {headers("Pier-Command", "65550"), []byte{0xff}, "LARK_BAD_PAYLOAD"},
		"bad set muted":          {headers("Pier-Command", "65551"), []byte{0xff}, "LARK_BAD_PAYLOAD"},
		"bad list members":       {headers("Pier-Command", "65552"), []byte{0xff}, "LARK_BAD_PAYLOAD"},
		"bad add members":        {headers("Pier-Command", "65553"), []byte{0xff}, "LARK_BAD_PAYLOAD"},
		"bad remove member":      {headers("Pier-Command", "65554"), []byte{0xff}, "LARK_BAD_PAYLOAD"},
		"bad leave":              {headers("Pier-Command", "65555"), []byte{0xff}, "LARK_BAD_PAYLOAD"},
		"bad set role":           {headers("Pier-Command", "65556"), []byte{0xff}, "LARK_BAD_PAYLOAD"},
		"bad transfer":           {headers("Pier-Command", "65557"), []byte{0xff}, "LARK_BAD_PAYLOAD"},
		"bad create upload":      {headers("Pier-Command", "65558"), []byte{0xff}, "LARK_BAD_PAYLOAD"},
		"bad download url":       {headers("Pier-Command", "65559"), []byte{0xff}, "LARK_BAD_PAYLOAD"},
	} {
		_, err := h.Reply(t.Context(), dove.Message{Headers: tc.headers, Payload: tc.payload})
		if code, _ := errs.Code.Outer(err); code != tc.code {
			t.Errorf("%s: %v, want %s", name, err, tc.code)
		}
		if !errors.Is(err, ErrUnknownApp) && !errors.Is(err, ErrUnknownCommand) && !errors.Is(err, ErrBadPayload) && !errors.Is(err, ErrUnauthenticated) && !errors.Is(err, chat.ErrAppUnusable) {
			t.Errorf("%s: %v is not a socket error", name, err)
		}
	}
}

func TestSignedCaller(t *testing.T) {
	secret := []byte(strings.Repeat("k", 32))
	on := []string{"app"}
	h := &Handler{Apps: served{}, Gateway: &apps.Verifier{Apps: func() []string { return on }, Config: ward.VerifierConfig{
		Issuer: "https://ward.test", GatewaySecrets: []string{base64.StdEncoding.EncodeToString(secret)},
	}}}
	signer, err := pass.NewSigner(pass.SignerConfig{Secret: secret})
	if err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{}
	if err := signer.Write(pass.MapCarrier(headers), pass.Identity{Subject: "u", App: "app", Session: "s", Device: "d", Platform: "ios"}); err != nil {
		t.Fatal(err)
	}
	c, err := h.Caller(dove.Message{Headers: headers})
	if err != nil || c.User != "u" || c.Session != "s" || c.Device != "d" || c.Platform != "ios" || c.App != "app" {
		t.Fatalf("caller %+v, %v", c, err)
	}
	on = []string{"other"} // app was turned off.
	if _, err := h.Caller(dove.Message{Headers: headers}); !errors.Is(err, ErrUnknownApp) {
		t.Errorf("an app that is off: %v", err)
	}
	unsigned := map[string]string{pass.HeaderSubject: "u", pass.HeaderApp: "app"}
	if _, err := h.Caller(dove.Message{Headers: unsigned}); !errors.Is(err, ErrUnauthenticated) && !errors.Is(err, chat.ErrAppUnusable) {
		t.Fatalf("unsigned identity: %v", err)
	}
}
