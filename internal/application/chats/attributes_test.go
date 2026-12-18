//go:build integration

package chats_test

import (
	"maps"
	"testing"

	"github.com/luminyra/lark/event"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
)

func TestAttributes(t *testing.T) {
	fx := setup(t, func(o *chats.Options) {
		o.Attributes = chat.AttributeLimits{MaxCount: 2, MaxKeyBytes: 16, MaxValueBytes: 16}
	})
	ctx := t.Context()
	id := team(t, fx)

	got, err := fx.svc.Attributes(ctx, admin, id)
	if err != nil || len(got) != 0 || got == nil {
		t.Fatalf("no attributes: %v, %v", got, err)
	}
	// Hidden by carol, the conversation stays hidden: attributes are the
	// backend's, no news to the members.
	if err := fx.svc.Hide(ctx, caller("carol"), id); err != nil {
		t.Fatal(err)
	}
	before := len(fx.events.messages)
	attrs, seq, err := fx.svc.SetAttributes(ctx, admin, id, map[string]string{"agent": "helper", "topic": "billing"}, nil)
	want := map[string]string{"agent": "helper", "topic": "billing"}
	if err != nil || seq == 0 || !maps.Equal(attrs, want) {
		t.Fatalf("set: %v %d %v", attrs, seq, err)
	}
	m := fx.events.messages[before].Message
	if len(fx.events.messages) != before+1 || m.Seq != seq || m.Kind != chat.System || m.SenderID != "" ||
		m.Content.System.Type != chat.AttributesChanged || !maps.Equal(m.Content.System.Attributes, want) || m.Content.System.ActorID != "" {
		t.Fatalf("system message %+v", m)
	}
	if fx.events.messages[before].Notify != nil {
		t.Error("an attribute change notifies")
	}
	v, err := fx.svc.Get(ctx, caller("alice"), id)
	if err != nil || !maps.Equal(v.Conversation.Attributes, want) || v.Member.Unread(v.Conversation) != 0 {
		t.Fatalf("get: %+v, %v", v, err)
	}
	if v, err := fx.svc.Get(ctx, caller("carol"), id); err != nil || !v.Member.Hidden {
		t.Errorf("carol's view: %+v, %v", v.Member, err)
	}

	// Setting what is there changes nothing and posts nothing.
	if attrs, seq, err := fx.svc.SetAttributes(ctx, admin, id, map[string]string{"agent": "helper"}, []string{"absent"}); err != nil || seq != 0 || !maps.Equal(attrs, want) {
		t.Errorf("no change: %v %d %v", attrs, seq, err)
	}
	_, _, err = fx.svc.SetAttributes(ctx, admin, id, map[string]string{"third": "x"}, nil)
	wantErr(t, "too many", err, chat.ErrInvalid)
	_, _, err = fx.svc.SetAttributes(ctx, admin, id, map[string]string{"bad key": "x"}, nil)
	wantErr(t, "bad key", err, chat.ErrInvalid)
	_, _, err = fx.svc.SetAttributes(ctx, admin, 0, map[string]string{"a": "x"}, nil)
	wantErr(t, "no ID", err, chat.ErrInvalid)
	_, _, err = fx.svc.SetAttributes(ctx, chats.Admin{App: "other"}, id, map[string]string{"a": "x"}, nil)
	wantErr(t, "another app", err, chat.ErrNotFound)
	_, err = fx.svc.Attributes(ctx, chats.Admin{App: "other"}, id)
	wantErr(t, "another app's read", err, chat.ErrNotFound)
	_, err = fx.svc.Attributes(ctx, admin, -1)
	wantErr(t, "bad ID read", err, chat.ErrInvalid)

	attrs, seq2, err := fx.svc.SetAttributes(ctx, admin, id, map[string]string{"agent": "planner"}, []string{"topic"})
	if err != nil || seq2 != seq+1 || !maps.Equal(attrs, map[string]string{"agent": "planner"}) {
		t.Fatalf("replace: %v %d %v", attrs, seq2, err)
	}

	// Lists filter by an attribute.
	other := team(t, fx)
	if _, _, err := fx.svc.SetAttributes(ctx, admin, other, map[string]string{"agent": "helper"}, nil); err != nil {
		t.Fatal(err)
	}
	for value, wantID := range map[string]int64{"planner": id, "helper": other} {
		views, next, err := fx.svc.ListViews(ctx, caller("alice"), chats.ListQuery{Filter: &chats.AttributeFilter{Key: "agent", Value: value}})
		if err != nil || next != "" || len(views) != 1 || views[0].Conversation.ID != wantID || views[0].Conversation.Attributes["agent"] != value {
			t.Errorf("agent=%s: %+v %v", value, views, err)
		}
	}
	if views, _, err := fx.svc.ListViews(ctx, caller("alice"), chats.ListQuery{Filter: &chats.AttributeFilter{Key: "agent", Value: "nobody"}}); err != nil || len(views) != 0 {
		t.Errorf("no match: %v %v", views, err)
	}
	if views, _, err := fx.svc.ListViews(ctx, caller("alice"), chats.ListQuery{}); err != nil || len(views) != 2 {
		t.Errorf("unfiltered: %v %v", len(views), err)
	}
	for name, f := range map[string]chats.AttributeFilter{"no key": {Value: "x"}, "no value": {Key: "agent"}} {
		_, _, err := fx.svc.ListViews(ctx, caller("alice"), chats.ListQuery{Filter: &f})
		wantErr(t, name, err, chat.ErrInvalid)
	}

	fx.faults(t, "SetAttributes", func() error {
		_, _, err := fx.svc.SetAttributes(ctx, admin, id, map[string]string{"step": "1"}, nil)
		return err
	})
	fx.faults(t, "Attributes", func() error { _, err := fx.svc.Attributes(ctx, admin, id); return err })
}

func TestFeedAttributesAndStreams(t *testing.T) {
	fx := setupFeed(t, true)
	ctx := t.Context()
	g, err := fx.svc.CreateGroup(ctx, caller("alice"), chats.GroupInput{Name: "Team", MemberIDs: []string{"agent:helper"}})
	if err != nil {
		t.Fatal(err)
	}
	id := g.Conversation.ID
	if _, _, err := fx.svc.SetAttributes(ctx, admin, id, map[string]string{"agent": "helper"}, nil); err != nil {
		t.Fatal(err)
	}
	helper := caller("agent:helper")
	st, _, err := fx.svc.StartStream(ctx, helper, chats.StreamInput{ConversationID: id, ClientMsgID: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.svc.AppendStream(ctx, helper, id, st.ID, 0, "Hi"); err != nil {
		t.Fatal(err)
	}
	m, _, err := fx.svc.FinishStream(ctx, helper, id, st.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	// Created, the attributes, and the finished message: a stream's
	// pieces are not events.
	got := fx.relay(t, 3)
	if len(got) != 3 {
		t.Fatalf("published %d events", len(got))
	}
	changed, err := event.Decode[event.ConversationData](got[1].ID, got[1].Payload)
	if err != nil || changed.Type != event.ConversationAttributesChanged || changed.Data.Attributes["agent"] != "helper" {
		t.Errorf("attributes event %+v: %v", changed, err)
	}
	created, err := event.Decode[event.MessageData](got[2].ID, got[2].Payload)
	if err != nil || created.Type != event.MessageCreated || created.Data.StreamID != st.ID || created.Data.Seq != m.Seq || created.Data.Content.Text != "Hi" {
		t.Errorf("message event %+v: %v", created, err)
	}
}
