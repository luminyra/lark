//go:build integration

package chats_test

import (
	"errors"
	"testing"
	"time"

	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
)

// streaming is a fixture whose streams expire after a minute of the clock,
// with texts of up to 20 bytes and two active streams per sender.
func streaming(t *testing.T) (*fixture, *clock, *limiter) {
	t.Helper()
	clk := newClock()
	appends := &limiter{allow: true}
	fx := setup(t, func(o *chats.Options) {
		o.Now = clk.now
		o.Limits = chat.Limits{MaxTextBytes: 20, MaxCustomBytes: 10}
		o.Defaults.MaxMentions = 2
		rules(o).StrictMentions = true
		o.Streams = chats.StreamRules{IdleTimeout: time.Minute, Retention: time.Hour, MaxActive: 2}
		o.AppendLimit = appends
	})
	return fx, clk, appends
}

func TestStreamLifecycle(t *testing.T) {
	fx, clk, _ := streaming(t)
	ctx := t.Context()
	id := team(t, fx)
	carol := caller("carol")

	fx.events.streams = nil
	st, duplicate, err := fx.svc.StartStream(ctx, carol, chats.StreamInput{ConversationID: id, ClientMsgID: "s1", Mentions: []string{"alice"}})
	if err != nil || duplicate || st.ID == 0 || st.State != chat.StreamActive || st.NextIndex != 0 || st.Seq != 0 ||
		!st.ExpiresAt.Equal(clk.now().UTC().Round(time.Microsecond).Add(time.Minute)) {
		t.Fatalf("start: %+v %v %v", st, duplicate, err)
	}
	if e := fx.events.streams[0]; len(fx.events.streams) != 1 || e.Delta != nil || e.Session != carol.Session || e.Stream.ID != st.ID || e.Type != chat.Group {
		t.Fatalf("start event %+v", fx.events.streams)
	}
	again, duplicate, err := fx.svc.StartStream(ctx, carol, chats.StreamInput{ConversationID: id, ClientMsgID: "s1"})
	if err != nil || !duplicate || again.ID != st.ID {
		t.Fatalf("start again: %+v %v %v", again, duplicate, err)
	}
	maxSeq := func() int64 {
		v, err := fx.svc.Get(ctx, caller("alice"), id)
		if err != nil {
			t.Fatal(err)
		}
		return v.Conversation.MaxSeq
	}
	seqBefore := maxSeq()

	for i, piece := range []string{"Hello", ", da", "rn it"} {
		out, err := fx.svc.AppendStream(ctx, carol, id, st.ID, i, piece)
		if err != nil || out.Duplicate || out.Stream.NextIndex != i+1 {
			t.Fatalf("append %d: %+v %v", i, out, err)
		}
		clk.advance(30 * time.Second) // appends keep it alive
	}
	// The pieces reach devices as members see them: once the filter masks
	// what they saw, the whole text replaces it.
	deltas := []chats.StreamDelta{}
	for _, e := range fx.events.streams[1:] {
		if e.Stream.Text != "" {
			t.Errorf("an event carries the text: %+v", e)
		}
		deltas = append(deltas, *e.Delta)
	}
	want := []chats.StreamDelta{{Index: 0, Text: "Hello"}, {Index: 1, Text: ", da"}, {Index: 2, Text: "Hello, **** it", Replace: true}}
	if len(deltas) != len(want) {
		t.Fatalf("deltas %+v", deltas)
	}
	for i := range want {
		if deltas[i] != want[i] {
			t.Errorf("delta %d: %+v, want %+v", i, deltas[i], want[i])
		}
	}
	// A retry changes nothing; a gap is refused.
	out, err := fx.svc.AppendStream(ctx, carol, id, st.ID, 1, ", da")
	if err != nil || !out.Duplicate || out.Stream.NextIndex != 3 || out.Stream.Text != "Hello, **** it" {
		t.Fatalf("retry: %+v %v", out, err)
	}
	_, err = fx.svc.AppendStream(ctx, carol, id, st.ID, 4, "!")
	wantErr(t, "gap", err, chat.ErrStreamOutOfOrder)
	_, err = fx.svc.AppendStream(ctx, carol, id, st.ID, 3, " and more and more")
	wantErr(t, "too long", err, chat.ErrTooLarge)
	_, err = fx.svc.AppendStream(ctx, caller("dave"), id, st.ID, 3, "!")
	wantErr(t, "another's stream", err, chat.ErrStreamNotFound)
	_, err = fx.svc.AppendStream(ctx, carol, id, st.ID+1000, 3, "!")
	wantErr(t, "no stream", err, chat.ErrStreamNotFound)
	_, err = fx.svc.AppendStream(ctx, caller("zed"), id, st.ID, 3, "!")
	wantErr(t, "a stranger", err, chat.ErrNotMember)
	_, err = fx.svc.AppendStream(ctx, carol, 0, st.ID, 3, "!")
	wantErr(t, "no conversation", err, chat.ErrInvalid)

	// Nothing took a seq; a member that comes in mid-stream reads it.
	if maxSeq() != seqBefore {
		t.Error("a stream took a seq")
	}
	live, err := fx.svc.Streams(ctx, caller("dave"), id, "")
	if err != nil || len(live) != 1 || live[0].ID != st.ID || live[0].Text != "Hello, **** it" || live[0].NextIndex != 3 {
		t.Fatalf("streams: %+v %v", live, err)
	}
	got, err := fx.svc.GetStream(ctx, caller("alice"), id, st.ID)
	if err != nil || got.Text != "Hello, **** it" || got.State != chat.StreamActive {
		t.Fatalf("get: %+v %v", got, err)
	}

	_, _, err = fx.svc.FinishStream(ctx, carol, id, st.ID, 2)
	wantErr(t, "a missing piece", err, chat.ErrStreamOutOfOrder)
	_, _, err = fx.svc.FinishStream(ctx, caller("dave"), id, st.ID, 3)
	wantErr(t, "another's finish", err, chat.ErrStreamNotFound)
	m, duplicate, err := fx.svc.FinishStream(ctx, carol, id, st.ID, 3)
	if err != nil || duplicate || m.Seq != seqBefore+1 || m.StreamID != st.ID || m.ClientMsgID != "s1" || m.Kind != chat.Text ||
		m.Content.Text != "Hello, **** it" || len(m.Content.Mentions) != 1 {
		t.Fatalf("finish: %+v %v %v", m, duplicate, err)
	}
	last := fx.events.streams[len(fx.events.streams)-1]
	if last.Stream.State != chat.StreamFinished || last.Stream.Seq != m.Seq || last.Delta != nil {
		t.Errorf("finish event %+v", last)
	}
	if n := fx.events.notices[len(fx.events.notices)-1]; n.Seq != m.Seq || !n.Mentioned("alice") {
		t.Errorf("finish notice %+v", n)
	}
	v, err := fx.svc.Get(ctx, carol, id)
	if err != nil || v.Member.Unread(v.Conversation) != 0 {
		t.Errorf("the sender has read their message: %+v %v", v.Member, err)
	}
	again2, duplicate, err := fx.svc.FinishStream(ctx, carol, id, st.ID, 3)
	if err != nil || !duplicate || again2.Seq != m.Seq {
		t.Errorf("finish again: %+v %v %v", again2, duplicate, err)
	}
	_, err = fx.svc.AppendStream(ctx, carol, id, st.ID, 3, "!")
	wantErr(t, "append after finish", err, chat.ErrStreamEnded)
	if live, err := fx.svc.Streams(ctx, caller("dave"), id, ""); err != nil || len(live) != 0 {
		t.Errorf("finished streams are not live: %+v %v", live, err)
	}
	if ended, err := fx.svc.AbortStream(ctx, carol, id, st.ID); err != nil || ended.State != chat.StreamFinished || ended.Seq != m.Seq {
		t.Errorf("abort after finish: %+v %v", ended, err)
	}
	// Starting it again finds it, finished.
	if again, duplicate, err := fx.svc.StartStream(ctx, carol, chats.StreamInput{ConversationID: id, ClientMsgID: "s1"}); err != nil || !duplicate || again.State != chat.StreamFinished {
		t.Errorf("start after finish: %+v %v %v", again, duplicate, err)
	}
}

func TestStreamRules(t *testing.T) {
	fx, clk, appends := streaming(t)
	ctx := t.Context()
	id := team(t, fx)
	alice, carol, dave := caller("alice"), caller("carol"), caller("dave")
	start := func(who chats.Caller, in chats.StreamInput) (chat.Stream, error) {
		if in.ConversationID == 0 {
			in.ConversationID = id
		}
		st, _, err := fx.svc.StartStream(ctx, who, in)
		return st, err
	}

	for name, c := range map[string]struct {
		in   chats.StreamInput
		want error
	}{
		"no conversation":   {chats.StreamInput{ConversationID: -1, ClientMsgID: "x"}, chat.ErrInvalid},
		"no client ID":      {chats.StreamInput{}, chat.ErrInvalid},
		"bad reply":         {chats.StreamInput{ClientMsgID: "x", ReplyToSeq: -1}, chat.ErrInvalid},
		"many mentions":     {chats.StreamInput{ClientMsgID: "x", Mentions: []string{"a", "b", "c"}}, chat.ErrInvalid},
		"stranger mention":  {chats.StreamInput{ClientMsgID: "x", Mentions: []string{"zed"}}, chat.ErrInvalid},
		"mention all":       {chats.StreamInput{ClientMsgID: "x", MentionAll: true}, chat.ErrForbidden},
		"reply to the void": {chats.StreamInput{ClientMsgID: "x", ReplyToSeq: 999}, chat.ErrMessageNotFound},
	} {
		_, err := start(carol, c.in)
		wantErr(t, name, err, c.want)
	}
	_, err := start(caller("zed"), chats.StreamInput{ClientMsgID: "x"})
	wantErr(t, "a stranger", err, chat.ErrNotMember)
	sent, _, err := fx.svc.Send(ctx, carol, chats.SendInput{ConversationID: id, Draft: text("m1", "hi")})
	if err != nil {
		t.Fatal(err)
	}
	_, err = start(carol, chats.StreamInput{ClientMsgID: "m1"})
	wantErr(t, "a message's client ID", err, chat.ErrInvalid)
	if _, err := start(alice, chats.StreamInput{ClientMsgID: "a1", MentionAll: true, ReplyToSeq: sent.Seq}); err != nil {
		t.Errorf("the owner mentions all in a reply: %v", err)
	}
	fx.limit.allow = false
	_, err = start(carol, chats.StreamInput{ClientMsgID: "x"})
	wantErr(t, "send rate", err, chat.ErrRateLimited)
	fx.limit.allow = true

	// Two active streams per sender per conversation.
	first, err := start(carol, chats.StreamInput{ClientMsgID: "c1"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := start(carol, chats.StreamInput{ClientMsgID: "c2"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = start(carol, chats.StreamInput{ClientMsgID: "c3"})
	wantErr(t, "a third stream", err, chat.ErrTooManyStreams)
	if _, err := start(dave, chats.StreamInput{ClientMsgID: "c3"}); err != nil {
		t.Errorf("another sender: %v", err)
	}

	appends.allow = false
	_, err = fx.svc.AppendStream(ctx, carol, id, first.ID, 0, "x")
	wantErr(t, "append rate", err, chat.ErrRateLimited)
	appends.allow = true

	// The filter rejecting the text ends the stream.
	if _, err := fx.svc.AppendStream(ctx, carol, id, first.ID, 0, "so "); err != nil {
		t.Fatal(err)
	}
	_, err = fx.svc.AppendStream(ctx, carol, id, first.ID, 1, "bad")
	wantErr(t, "rejected", err, chat.ErrRejected)
	if got, err := fx.svc.GetStream(ctx, dave, id, first.ID); err != nil || got.State != chat.StreamRejected || got.Text != "" {
		t.Errorf("rejected stream %+v %v", got, err)
	}
	_, err = fx.svc.AppendStream(ctx, carol, id, first.ID, 1, "ok")
	wantErr(t, "after rejection", err, chat.ErrStreamEnded)
	_, _, err = fx.svc.FinishStream(ctx, carol, id, first.ID, 1)
	wantErr(t, "finish after rejection", err, chat.ErrStreamEnded)

	// Silence stops appends and finishes, not aborts.
	if err := fx.svc.SetMemberSilence(ctx, alice, id, "carol", clk.now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	_, err = fx.svc.AppendStream(ctx, carol, id, second.ID, 0, "x")
	wantErr(t, "silenced append", err, chat.ErrMemberSilenced)
	_, err = start(carol, chats.StreamInput{ClientMsgID: "c4"})
	wantErr(t, "silenced start", err, chat.ErrMemberSilenced)
	if err := fx.svc.SetMemberSilence(ctx, alice, id, "carol", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.svc.AppendStream(ctx, carol, id, second.ID, 0, "x"); err != nil {
		t.Fatal(err)
	}
	if err := fx.svc.SetMemberSilence(ctx, alice, id, "carol", clk.now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	_, _, err = fx.svc.FinishStream(ctx, carol, id, second.ID, 1)
	wantErr(t, "silenced finish", err, chat.ErrMemberSilenced)
	aborted, err := fx.svc.AbortStream(ctx, carol, id, second.ID)
	if err != nil || aborted.State != chat.StreamAborted || aborted.Text != "x" {
		t.Fatalf("abort: %+v %v", aborted, err)
	}
	if again, err := fx.svc.AbortStream(ctx, carol, id, second.ID); err != nil || again.State != chat.StreamAborted {
		t.Errorf("abort again: %+v %v", again, err)
	}
	_, err = fx.svc.AbortStream(ctx, dave, id, second.ID)
	wantErr(t, "another's abort", err, chat.ErrStreamNotFound)
	_, err = fx.svc.AbortStream(ctx, carol, 0, second.ID)
	wantErr(t, "abort without a conversation", err, chat.ErrInvalid)
	_, _, err = fx.svc.FinishStream(ctx, carol, 0, second.ID, 1)
	wantErr(t, "finish without a conversation", err, chat.ErrInvalid)
	_, err = fx.svc.Streams(ctx, caller("zed"), id, "")
	wantErr(t, "a stranger's list", err, chat.ErrNotMember)
	_, err = fx.svc.Streams(ctx, dave, 0, "")
	wantErr(t, "list without a conversation", err, chat.ErrInvalid)
	_, err = fx.svc.GetStream(ctx, caller("zed"), id, second.ID)
	wantErr(t, "a stranger's read", err, chat.ErrNotMember)
	_, err = fx.svc.GetStream(ctx, dave, 0, second.ID)
	wantErr(t, "read without a conversation", err, chat.ErrInvalid)
	_, err = fx.svc.GetStream(ctx, dave, id, 1<<40)
	wantErr(t, "read of no stream", err, chat.ErrStreamNotFound)
}

func TestStreamFinishChecks(t *testing.T) {
	fx, _, _ := streaming(t)
	ctx := t.Context()
	alice := caller("alice")
	d, err := fx.svc.CreateDirect(ctx, alice, "bob")
	if err != nil {
		t.Fatal(err)
	}
	id := d.Conversation.ID
	st, _, err := fx.svc.StartStream(ctx, alice, chats.StreamInput{ConversationID: id, ClientMsgID: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = fx.svc.FinishStream(ctx, alice, id, st.ID, 0)
	wantErr(t, "an empty stream", err, chat.ErrInvalid)
	if _, err := fx.svc.AppendStream(ctx, alice, id, st.ID, 0, "hi"); err != nil {
		t.Fatal(err)
	}
	// The backend denies the pair meanwhile: the message is not posted.
	if _, _, err := fx.svc.SetDirectAccess(ctx, admin, "alice", "bob", false, 1); err != nil {
		t.Fatal(err)
	}
	_, _, err = fx.svc.FinishStream(ctx, alice, id, st.ID, 1)
	wantErr(t, "denied pair", err, chat.ErrContactDenied)
	_, _, err = fx.svc.StartStream(ctx, alice, chats.StreamInput{ConversationID: id, ClientMsgID: "s2"})
	wantErr(t, "denied start", err, chat.ErrContactDenied)
	if _, _, err := fx.svc.SetDirectAccess(ctx, admin, "alice", "bob", true, 2); err != nil {
		t.Fatal(err)
	}
	// A message took the client ID meanwhile.
	if _, _, err := fx.svc.Send(ctx, alice, chats.SendInput{ConversationID: id, Draft: text("s1", "sent")}); err != nil {
		t.Fatal(err)
	}
	_, _, err = fx.svc.FinishStream(ctx, alice, id, st.ID, 1)
	wantErr(t, "client ID taken", err, chat.ErrInvalid)
}

func TestStreamExpiry(t *testing.T) {
	fx, clk, _ := streaming(t)
	ctx := t.Context()
	id := team(t, fx)
	carol, dave := caller("carol"), caller("dave")
	start := func(who chats.Caller, client string) chat.Stream {
		t.Helper()
		st, _, err := fx.svc.StartStream(ctx, who, chats.StreamInput{ConversationID: id, ClientMsgID: client})
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	swept, appended, finished, aborted, kept := start(carol, "c1"), start(carol, "c2"), start(dave, "d1"), start(dave, "d2"), start(caller("alice"), "a1")
	clk.advance(59 * time.Second)
	if _, err := fx.svc.AppendStream(ctx, caller("alice"), id, kept.ID, 0, "still here"); err != nil {
		t.Fatal(err)
	}
	clk.advance(2 * time.Second)

	if got, err := fx.svc.GetStream(ctx, dave, id, swept.ID); err != nil || got.State != chat.StreamExpired {
		t.Errorf("an idle stream reads as expired: %+v %v", got, err)
	}
	if live, err := fx.svc.Streams(ctx, dave, id, ""); err != nil || len(live) != 1 || live[0].ID != kept.ID {
		t.Errorf("live streams: %+v %v", live, err)
	}
	// Whoever touches an idle stream first ends it.
	_, err := fx.svc.AppendStream(ctx, carol, id, appended.ID, 0, "late")
	wantErr(t, "late append", err, chat.ErrStreamEnded)
	_, _, err = fx.svc.FinishStream(ctx, dave, id, finished.ID, 0)
	wantErr(t, "late finish", err, chat.ErrStreamEnded)
	if got, err := fx.svc.AbortStream(ctx, dave, id, aborted.ID); err != nil || got.State != chat.StreamExpired {
		t.Errorf("late abort: %+v %v", got, err)
	}
	fx.events.streams = nil
	n, err := fx.svc.ExpireStreams(ctx, 10)
	if err != nil || n != 1 {
		t.Fatalf("expired %d: %v", n, err)
	}
	if len(fx.events.streams) != 1 || fx.events.streams[0].Stream.ID != swept.ID || fx.events.streams[0].Stream.State != chat.StreamExpired || fx.events.streams[0].Session != "" {
		t.Errorf("expiry events %+v", fx.events.streams)
	}
	for _, st := range []chat.Stream{swept, appended, finished} {
		if got, err := fx.svc.GetStream(ctx, dave, id, st.ID); err != nil || got.State != chat.StreamExpired {
			t.Errorf("stream %d: %+v %v", st.ID, got, err)
		}
	}
	if n, err := fx.svc.ExpireStreams(ctx, 10); err != nil || n != 0 {
		t.Errorf("expired again %d: %v", n, err)
	}
	// An expired stream frees its sender's place.
	start(carol, "c3")
	start(carol, "c4")

	// The housekeeping deletes ended streams after the retention, which
	// counts from the database's clock.
	clk.advance(-3 * time.Hour)
	old := start(dave, "d3")
	if _, err := fx.svc.AbortStream(ctx, dave, id, old.ID); err != nil {
		t.Fatal(err)
	}
	if err := fx.svc.Housekeep(ctx); err != nil {
		t.Fatal(err)
	}
	_, err = fx.svc.GetStream(ctx, dave, id, old.ID)
	wantErr(t, "deleted", err, chat.ErrStreamNotFound)
	if _, err := fx.svc.GetStream(ctx, dave, id, swept.ID); err != nil {
		t.Errorf("a recent stream: %v", err)
	}

	clk.advance(3 * time.Hour)
	fx.faults(t, "ExpireStreams", func() error {
		clk.advance(2 * time.Minute)
		_, err := fx.svc.ExpireStreams(ctx, 10)
		return err
	})
}

func TestStreamsOfDeletedUsers(t *testing.T) {
	fx, _, _ := streaming(t)
	ctx := t.Context()
	id := team(t, fx)
	st, _, err := fx.svc.StartStream(ctx, caller("carol"), chats.StreamInput{ConversationID: id, ClientMsgID: "c1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := fx.svc.UserDeleted(ctx, "app", "carol", time.Now()); err != nil {
		t.Fatal(err)
	}
	_, err = fx.svc.GetStream(ctx, caller("dave"), id, st.ID)
	wantErr(t, "anonymized", err, chat.ErrStreamNotFound)
}

func TestStreamsSurviveFailures(t *testing.T) {
	fx, _, _ := streaming(t)
	ctx := t.Context()
	id := team(t, fx)
	carol := caller("carol")
	question, _, err := fx.svc.Send(ctx, caller("dave"), chats.SendInput{ConversationID: id, Draft: text("q", "why?")})
	if err != nil {
		t.Fatal(err)
	}
	var st chat.Stream
	fx.faults(t, "StartStream", func() (err error) {
		st, _, err = fx.svc.StartStream(ctx, carol, chats.StreamInput{ConversationID: id, ClientMsgID: "c1", Mentions: []string{"dave"}, ReplyToSeq: question.Seq})
		return err
	})
	fx.faults(t, "StartStream again", func() error {
		_, _, err := fx.svc.StartStream(ctx, carol, chats.StreamInput{ConversationID: id, ClientMsgID: "c1"})
		return err
	})
	for i, piece := range []string{"one ", "da", "rn"} {
		fx.faults(t, "AppendStream", func() error {
			_, err := fx.svc.AppendStream(ctx, carol, id, st.ID, i, piece)
			return err
		})
	}
	fx.faults(t, "Streams", func() error { _, err := fx.svc.Streams(ctx, carol, id, ""); return err })
	fx.faults(t, "GetStream", func() error { _, err := fx.svc.GetStream(ctx, carol, id, st.ID); return err })
	fx.faults(t, "FinishStream", func() error { _, _, err := fx.svc.FinishStream(ctx, carol, id, st.ID, 3); return err })
	fx.faults(t, "FinishStream again", func() error { _, _, err := fx.svc.FinishStream(ctx, carol, id, st.ID, 3); return err })
	other, _, err := fx.svc.StartStream(ctx, carol, chats.StreamInput{ConversationID: id, ClientMsgID: "c2"})
	if err != nil {
		t.Fatal(err)
	}
	fx.faults(t, "AbortStream", func() error { _, err := fx.svc.AbortStream(ctx, carol, id, other.ID); return err })
	rejected, _, err := fx.svc.StartStream(ctx, carol, chats.StreamInput{ConversationID: id, ClientMsgID: "c3"})
	if err != nil {
		t.Fatal(err)
	}
	fx.faults(t, "AppendStream rejected", func() error {
		_, err := fx.svc.AppendStream(ctx, carol, id, rejected.ID, 0, "bad")
		if errors.Is(err, chat.ErrRejected) {
			return nil
		}
		return err
	})
	fx.faults(t, "Housekeep", func() error { return fx.svc.Housekeep(ctx) })
}
