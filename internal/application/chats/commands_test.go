package chats

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/writ"
)

type counter struct {
	allow bool
	keys  []string
}

func (c *counter) Allow(_ context.Context, key string) bool {
	c.keys = append(c.keys, key)
	return c.allow
}

func echo[In any]() writ.Func[In, In] {
	return func(_ context.Context, in In) (In, error) { return in, nil }
}

func TestLimit(t *testing.T) {
	if limit(nil) != nil {
		t.Fatal("a nil limiter adds a layer")
	}
	l := &counter{}
	cmd := writ.NewCommand("t.Hide", echo[Hide](), limit(l))
	if _, err := cmd.Handle(t.Context(), Hide{App: "app", User: "ada"}); !errors.Is(err, chat.ErrRateLimited) {
		t.Fatalf("limited: %v", err)
	}
	l.allow = true
	if _, err := cmd.Handle(t.Context(), Hide{App: "app", User: "ada"}); err != nil {
		t.Fatal(err)
	}
	// An input without a caller is not counted.
	if _, err := writ.NewCommand("t.Expire", echo[ExpireStream](), limit(l)).Handle(t.Context(), ExpireStream{}); err != nil {
		t.Fatal(err)
	}
	if len(l.keys) != 2 || l.keys[0] != "app:ada" {
		t.Fatalf("keys %v", l.keys)
	}
}

func TestBefore(t *testing.T) {
	calls := 0
	prepare := func(c Leave) (Leave, error) {
		calls++
		if c.ConversationID < 0 {
			return c, chat.ErrForbidden
		}
		c.ConversationID++
		return c, nil
	}
	cmd := writ.NewCommand("t.Leave", echo[Leave](), before[Leave, Leave](prepare))
	got, err := cmd.Handle(t.Context(), Leave{ConversationID: 1})
	if err != nil || got.ConversationID != 2 {
		t.Fatalf("prepared %+v, %v", got, err)
	}
	if got, err := cmd.Handle(t.Context(), Leave{ConversationID: -1}); !errors.Is(err, chat.ErrForbidden) || got.ConversationID != 0 {
		t.Fatalf("refused %+v, %v", got, err)
	}
	if calls != 2 {
		t.Fatalf("%d calls", calls)
	}
}

// An outcome's failure fails the command after the layers inside it, the
// transaction among them, succeeded.
func TestSettled(t *testing.T) {
	committed := 0
	commit := writ.Middleware(func(ctx context.Context, _ writ.Call, next func(context.Context) error) error {
		err := next(ctx)
		if err == nil {
			committed++
		}
		return err
	})
	out := Appended{Stream: chat.Stream{ID: 9}}
	h := writ.Func[AppendStream, Appended](func(context.Context, AppendStream) (Appended, error) { return out, nil })
	cmd := writ.NewCommand("t.Append", h, settled[AppendStream, Appended](), commit)
	if got, err := cmd.Handle(t.Context(), AppendStream{}); err != nil || got.Stream.ID != 9 {
		t.Fatalf("%+v, %v", got, err)
	}
	out = Appended{Stream: chat.Stream{ID: 9}, ended: chat.ErrStreamEnded}
	if got, err := cmd.Handle(t.Context(), AppendStream{}); !errors.Is(err, chat.ErrStreamEnded) || got.Stream.ID != 0 {
		t.Fatalf("ended: %+v, %v", got, err)
	}
	failing := writ.Func[FinishStream, Finished](func(context.Context, FinishStream) (Finished, error) { return Finished{}, errors.New("boom") })
	if _, err := writ.NewCommand("t.Finish", failing, settled[FinishStream, Finished](), commit).Handle(t.Context(), FinishStream{}); err == nil {
		t.Fatal("no error")
	}
	if committed != 2 {
		t.Fatalf("%d commits", committed)
	}
}

// The domain's refusals log at info level, as the caller's doing, and
// other failures at error level.
func TestRefused(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	for _, c := range []struct {
		err   error
		level string
	}{
		{chat.ErrNotFound, "INFO"},
		{chat.Invalid("seq", "seq is required"), "INFO"},
		{fmt.Errorf("send: %w", chat.ErrRateLimited), "INFO"},
		{chat.ErrStreamEnded, "INFO"},
		{errors.New("database down"), "ERROR"},
		{nil, "DEBUG"},
	} {
		if Refused(c.err) != (c.level == "INFO") {
			t.Errorf("Refused(%v)", c.err)
		}
		buf.Reset()
		fail := writ.Func[Hide, struct{}](func(context.Context, Hide) (struct{}, error) { return struct{}{}, c.err })
		_, err := writ.NewCommand("t.Hide", fail, writ.Log(logger, writ.RefusedWhen(Refused))).Handle(t.Context(), Hide{})
		if !errors.Is(err, c.err) || !strings.Contains(buf.String(), `"level":"`+c.level+`"`) {
			t.Errorf("%v: %v, logged %s", c.err, err, buf.String())
		}
	}
}

// Inputs validate what they can by themselves, before any I/O.
func TestValidate(t *testing.T) {
	ada := Caller{App: "app", User: "ada"}
	op := Operator{App: "app", ID: "root"}
	name := "  "
	for i, in := range []interface{ Validate() error }{
		CreateDirect{ada, "ada"},
		CreateGroup{ada, GroupInput{Name: ""}},
		CreateGroup{ada, GroupInput{Name: "team", AvatarKey: "other/avatars/a"}},
		CreateGroup{ada, GroupInput{Name: "team", ClientGroupID: "a b"}},
		CreateGroup{ada, GroupInput{Name: "team", ClientGroupID: strings.Repeat("a", 65)}},
		AdminCreateGroup{Admin{App: "app"}, "", GroupInput{Name: "team"}, nil},
		AdminCreateGroup{Admin{App: "app"}, "ada", GroupInput{Name: "team", MemberIDs: []string{"a b"}}, nil},
		UpdateGroup{Caller: ada, ConversationID: 0},
		UpdateGroup{Caller: ada, ConversationID: 1, Name: &name},
		AddMembers{ada, 1, []string{"ada"}},
		AdminAddMembers{Admin{App: "app"}, 1, nil},
		RemoveMember{ada, 1, "ada"},
		SetRole{ada, 1, "", chat.Admin},
		Transfer{ada, 1, "ada"},
		SetMemberSilence{ada, 1, "ada", time.Time{}},
		SendMessage{ada, SendInput{}},
		SendMessage{ada, SendInput{PeerID: "ada"}},
		MarkRead{ada, 1, -1},
		Recall{ada, 1, 0},
		Edit{ada, 0, 1, EditInput{}},
		ClearHistory{ada, 1, 0},
		SetDirectAccess{Admin{App: "app"}, "ada", "bob", true, 0},
		SetDirectAccess{Admin{App: "app"}, "ada", "ada", true, 1},
		StartStream{ada, StreamInput{ConversationID: 1}},
		StartStream{ada, StreamInput{ConversationID: 1, ClientMsgID: "c", ReplyToSeq: -1}},
		AppendStream{Caller: ada},
		FinishStream{Caller: ada},
		AbortStream{Caller: ada},
		Disband{ada, 0}, Hide{ada, 0}, Unhide{ada, 0}, SetMuted{ada, 0, true}, SetPinned{ada, 0, true}, MarkUnread{ada, 0}, Leave{ada, 0},
		SetGroupSilence{ada, 0, true}, SetAttributes{Admin{App: "app"}, 0, nil, nil},
		ReportMessages{ada, 0, []int64{1}, "spam", ""},
		ReportMessages{ada, 1, nil, "spam", ""},
		ReportMessages{ada, 1, make([]int64, 21), "spam", ""},
		ReportMessages{ada, 1, []int64{1, 0}, "spam", ""},
		ReportMessages{ada, 1, []int64{1}, "", ""},
		ReportMessages{ada, 1, []int64{1}, "spam", strings.Repeat("é", 501)},
		ReportMessages{ada, 1, []int64{1}, "spam", "a\x00"},
		OperatorSilenceGroup{op, 0, true, "why"}, OperatorSilenceGroup{op, 1, true, " "}, OperatorSilenceGroup{op, 1, true, strings.Repeat("a", 501)},
		OperatorDisband{op, 0, "why"}, OperatorDisband{op, 1, ""},
		OperatorSilenceMember{op, 1, "", time.Time{}, "why"}, OperatorSilenceMember{op, 1, "ada", time.Time{}, ""},
		OperatorRemoveMember{op, 1, "a b", "why"}, OperatorRemoveMember{op, 1, "ada", ""},
		OpenReport{op, 0},
		RecallReported{op, 0, 1, "why"}, RecallReported{op, 1, 0, "why"}, RecallReported{op, 1, 1, ""},
		SettleReport{op, 0, "why", Settlement{Dismiss: true}}, SettleReport{op, 1, "", Settlement{Dismiss: true}},
		SettleReport{op, 1, "why", Settlement{}}, SettleReport{op, 1, "why", Settlement{Dismiss: true, Recall: true}},
		SettleReport{op, 1, "why", Settlement{Silence: []string{"bob"}}}, SettleReport{op, 1, "why", Settlement{Recall: true, Until: time.Now()}},
	} {
		if err := in.Validate(); !errors.Is(err, chat.ErrInvalid) {
			t.Errorf("%d %T: %v", i, in, err)
		}
	}
	for _, in := range []interface{ Validate() error }{
		CreateDirect{ada, "bob"},
		CreateGroup{ada, GroupInput{Name: "team", MemberIDs: []string{"bob", "bob"}}},
		CreateGroup{ada, GroupInput{Name: "team", ClientGroupID: strings.Repeat("a", 64)}},
		AdminCreateGroup{Admin{App: "app"}, "ada", GroupInput{Name: "team"}, nil},
		SendMessage{ada, SendInput{PeerID: "bob"}},
		SendMessage{ada, SendInput{ConversationID: 1}},
		UpdateGroup{Caller: ada, ConversationID: 1},
		ReportMessages{ada, 1, []int64{3, 1}, "spam", strings.Repeat("é", 500)},
		SettleReport{op, 1, "why", Settlement{Dismiss: true}},
		SettleReport{op, 1, "why", Settlement{Recall: true, Silence: []string{"bob"}, Until: time.Now()}},
	} {
		if err := in.Validate(); err != nil {
			t.Errorf("%T: %v", in, err)
		}
	}
}

func TestNewNeedsPorts(t *testing.T) {
	if _, err := New(Options{}); err == nil {
		t.Fatal("no error")
	}
}
