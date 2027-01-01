package rpc

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/luminyra/errs"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/seal"
	"github.com/luminyra/trans"
	"github.com/luminyra/ward/sdk/go/apps"
)

// The client reads an error's code and public message, never the text of its
// cause.
func TestToPublic(t *testing.T) {
	plain := errors.New("plain")
	if toPublic(plain) != plain { //nolint:errorlint // the very same error must come back, not one that wraps it
		t.Error("an internal error changed")
	}
	const secret = "UPDATE members: dial tcp 10.0.0.5:5432"
	for _, tc := range []struct {
		err             error
		code            trans.Code
		reason, message string
	}{
		{chat.Invalid("text", "text is required"), trans.InvalidArgument, "LARK_INVALID_ARGUMENT", "text is required"},
		{errs.Wrap(chat.ErrAccessConflict, secret), trans.Aborted, "LARK_ACCESS_CONFLICT", "Another decision has this revision."},
		{errs.Wrap(chat.ErrGroupDisbanded, secret), trans.FailedPrecondition, "LARK_GROUP_DISBANDED", "The group was disbanded."},
		{errs.New(secret, errs.Code.Attr("LARK_NOT_MEMBER")), trans.PermissionDenied, "LARK_NOT_MEMBER", ""},
	} {
		p := trans.Public(toPublic(tc.err))
		if p.Code != tc.code || p.Reason != tc.reason || tc.message != "" && p.Message != tc.message {
			t.Errorf("answered %v %q %q, want %v %q %q", p.Code, p.Reason, p.Message, tc.code, tc.reason, tc.message)
		}
		if p.Message == "" || strings.Contains(p.Message, "10.0.0.5") {
			t.Errorf("the client reads %q", p.Message)
		}
	}
}

// served serves one app, app, whose key is lark_1.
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

func (served) Key(digest string) (string, bool) {
	for key, app := range map[string]string{"lark_1": "app", "lark_2": "off", "lark_3": "broken"} {
		if digest == apps.KeyDigest(key) {
			return app, true
		}
	}
	return "", false
}

func TestKeys(t *testing.T) {
	auth := Auth{Apps: served{}}
	for key, want := range map[string]string{"lark_1": "", "lark_2": "LARK_UNKNOWN_APP", "lark_3": "LARK_APP_UNUSABLE", "lark_4": "LARK_UNAUTHENTICATED"} {
		ctx, err := auth.Authenticate(t.Context(), "bearer "+key)
		if want != "" {
			if p := trans.Public(err); err == nil || p.Reason != want {
				t.Errorf("%s: %v", key, err)
			}
			continue
		}
		if admin, bad := auth.Admin(ctx); err != nil || bad != nil || admin.App != "app" || seal.RequireScopes(ctx, AdminScope) != nil {
			t.Errorf("%s: %v %v %v", key, admin, err, bad)
		}
		if _, err := auth.Caller(ctx); !errors.Is(err, errNotUser) {
			t.Errorf("a key as a user: %v", err)
		}
	}
}

func TestCallerNeedsClaims(t *testing.T) {
	if _, err := (Auth{Apps: served{}}).Caller(context.Background()); err == nil {
		t.Error("caller without claims")
	}
}

func TestEveryMethodNeedsACaller(t *testing.T) {
	s := &Server{Auth: Auth{Apps: served{}}}
	ctx := context.Background()
	calls := map[string]func() error{
		"SendMessage":                func() error { _, err := s.SendMessage(ctx, nil); return err },
		"PullMessages":               func() error { _, err := s.PullMessages(ctx, nil); return err },
		"SearchMessages":             func() error { _, err := s.SearchMessages(ctx, nil); return err },
		"MarkRead":                   func() error { _, err := s.MarkRead(ctx, nil); return err },
		"MarkUnread":                 func() error { _, err := s.MarkUnread(ctx, nil); return err },
		"Typing":                     func() error { _, err := s.Typing(ctx, nil); return err },
		"Sync":                       func() error { _, err := s.Sync(ctx, nil); return err },
		"RecallMessage":              func() error { _, err := s.RecallMessage(ctx, nil); return err },
		"EditMessage":                func() error { _, err := s.EditMessage(ctx, nil); return err },
		"ReportMessages":             func() error { _, err := s.ReportMessages(ctx, nil); return err },
		"AddReaction":                func() error { _, err := s.AddReaction(ctx, nil); return err },
		"RemoveReaction":             func() error { _, err := s.RemoveReaction(ctx, nil); return err },
		"ListReactions":              func() error { _, err := s.ListReactions(ctx, nil); return err },
		"CreateDirectConversation":   func() error { _, err := s.CreateDirectConversation(ctx, nil); return err },
		"CreateGroup":                func() error { _, err := s.CreateGroup(ctx, nil); return err },
		"GetConversation":            func() error { _, err := s.GetConversation(ctx, nil); return err },
		"ListConversations":          func() error { _, err := s.ListConversations(ctx, nil); return err },
		"UpdateGroup":                func() error { _, err := s.UpdateGroup(ctx, nil); return err },
		"DisbandGroup":               func() error { _, err := s.DisbandGroup(ctx, nil); return err },
		"UnhideConversation":         func() error { _, err := s.UnhideConversation(ctx, nil); return err },
		"HideConversation":           func() error { _, err := s.HideConversation(ctx, nil); return err },
		"SetMuted":                   func() error { _, err := s.SetMuted(ctx, nil); return err },
		"ListMembers":                func() error { _, err := s.ListMembers(ctx, nil); return err },
		"AddMembers":                 func() error { _, err := s.AddMembers(ctx, nil); return err },
		"RemoveMember":               func() error { _, err := s.RemoveMember(ctx, nil); return err },
		"LeaveConversation":          func() error { _, err := s.LeaveConversation(ctx, nil); return err },
		"SetMemberRole":              func() error { _, err := s.SetMemberRole(ctx, nil); return err },
		"TransferOwnership":          func() error { _, err := s.TransferOwnership(ctx, nil); return err },
		"CreateUpload":               func() error { _, err := s.CreateUpload(ctx, nil); return err },
		"GetRules":                   func() error { _, err := s.GetRules(ctx, nil); return err },
		"GetNotificationSettings":    func() error { _, err := s.GetNotificationSettings(ctx, nil); return err },
		"UpdateNotificationSettings": func() error { _, err := s.UpdateNotificationSettings(ctx, nil); return err },
		"GetDownloadURL":             func() error { _, err := s.GetDownloadURL(ctx, nil); return err },
		"SetMemberSilence":           func() error { _, err := s.SetMemberSilence(ctx, nil); return err },
		"SetGroupSilence":            func() error { _, err := s.SetGroupSilence(ctx, nil); return err },
		"ClearHistory":               func() error { _, err := s.ClearHistory(ctx, nil); return err },
		"SetPinned":                  func() error { _, err := s.SetPinned(ctx, nil); return err },
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, errNoApp) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestEveryAdminMethodNeedsAnAdmin(t *testing.T) {
	s := &AdminServer{Auth: Auth{Apps: served{}}}
	ctx := context.Background()
	calls := map[string]func() error{
		"SetDirectAccess": func() error { _, err := s.SetDirectAccess(ctx, nil); return err },
		"GetDirectAccess": func() error { _, err := s.GetDirectAccess(ctx, nil); return err },
		"AddMembers":      func() error { _, err := s.AddMembers(ctx, nil); return err },
		"CreateGroup":     func() error { _, err := s.CreateGroup(ctx, nil); return err },
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, errNotAdmin) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
