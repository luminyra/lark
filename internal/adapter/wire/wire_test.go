package wire

import (
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestCount32(t *testing.T) {
	for n, want := range map[int]int32{-1: 0, 0: 0, 7: 7, math.MaxInt32: math.MaxInt32, math.MaxInt32 + 1: math.MaxInt32} {
		if got := count32(n); got != want {
			t.Fatalf("count32(%d) = %d, want %d", n, got, want)
		}
	}
}

func TestSearch(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	in, err := SearchInput(&chatv1.SearchMessagesRequest{
		Query: "tea", ConversationId: 4, SenderId: "ada", Kinds: []chatv1.MessageKind{chatv1.MessageKind_MESSAGE_KIND_FILE, 300},
		StartTime: timestamppb.New(at), EndTime: timestamppb.New(at.Add(time.Hour)), PageSize: 5, PageToken: "p",
	})
	if err != nil || in.Query != "tea" || in.ConversationID != 4 || in.SenderID != "ada" || in.Size != 5 || in.Token != "p" ||
		len(in.Kinds) != 2 || in.Kinds[0] != chat.File || in.Kinds[1].Counts() || !in.From.Equal(at) || !in.Until.Equal(at.Add(time.Hour)) {
		t.Fatalf("input %+v, %v", in, err)
	}
	if in, err := SearchInput(&chatv1.SearchMessagesRequest{Query: "tea"}); err != nil || !in.From.IsZero() || !in.Until.IsZero() {
		t.Fatalf("no times: %+v, %v", in, err)
	}
	if _, err := SearchInput(&chatv1.SearchMessagesRequest{StartTime: &timestamppb.Timestamp{Nanos: -1}}); !errors.Is(err, chat.ErrInvalid) {
		t.Fatalf("invalid time: %v", err)
	}
	pb := Found([]chat.Found{{
		Message:    chat.Message{ID: 9, Kind: chat.File},
		Highlights: []chat.Highlight{{Field: chat.FieldFileName, Start: 1, End: 4}},
	}}, "next")
	hit := pb.GetHits()[0]
	if pb.GetNextPageToken() != "next" || hit.GetMessage().GetMessageId() != 9 || hit.GetHighlights()[0].GetField() != chatv1.SearchField_SEARCH_FIELD_FILE_NAME ||
		hit.GetHighlights()[0].GetStart() != 1 || hit.GetHighlights()[0].GetEnd() != 4 {
		t.Fatalf("found %v", pb)
	}
}

func TestReactions(t *testing.T) {
	event := chat.Message{Kind: chat.React, TargetSeq: 3, Content: chat.Content{Reaction: &chat.ReactionChange{Emoji: "👍", Removed: true, Count: 2}}}
	counts := []chat.ReactionCount{{Emoji: "👍", Count: 2, Mine: true}}
	pb, list := Reacted(chats.Reacted{Event: &event, Reactions: counts})
	if r := pb.GetReaction(); pb.GetKind() != chatv1.MessageKind_MESSAGE_KIND_REACTION || pb.GetTargetSeq() != 3 || r.GetEmoji() != "👍" || !r.GetRemoved() || r.GetCount() != 2 {
		t.Fatalf("event %v", pb)
	}
	if len(list) != 1 || list[0].GetEmoji() != "👍" || list[0].GetCount() != 2 || !list[0].GetMine() {
		t.Fatalf("counts %v", list)
	}
	if pb, list := Reacted(chats.Reacted{}); pb != nil || list != nil {
		t.Fatalf("nothing: %v %v", pb, list)
	}
	if m := Message(chat.Message{Kind: chat.Text, Reactions: counts}); len(m.GetReactions()) != 1 || m.GetReaction() != nil {
		t.Fatalf("message %v", m)
	}
	page := Reactions([]chat.Reaction{{UserID: "ada", Emoji: "👍", At: time.Unix(5, 0)}}, "next")
	if r := page.GetReactions()[0]; page.GetNextPageToken() != "next" || r.GetUserId() != "ada" || r.GetEmoji() != "👍" || r.GetCreateTime().GetSeconds() != 5 {
		t.Fatalf("page %v", page)
	}
}

func TestMentionsAndReplies(t *testing.T) {
	in := Draft(&chatv1.SendMessageRequest{
		ConversationId: 4, ClientMsgId: "c1", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "@Ada look",
		Mentions: []string{"ada"}, MentionAll: true, ReplyToSeq: 3,
	})
	if in.ReplyToSeq != 3 || !slices.Equal(in.Content.Mentions, []string{"ada"}) || !in.Content.MentionAll {
		t.Fatalf("draft %+v", in)
	}
	pb := Message(chat.Message{Kind: chat.Text, Content: in.Content, ReplyToSeq: in.ReplyToSeq})
	if pb.GetReplyToSeq() != 3 || !slices.Equal(pb.GetMentions(), []string{"ada"}) || !pb.GetMentionAll() {
		t.Fatalf("message %v", pb)
	}
	edit := Edit(&chatv1.EditMessageRequest{Text: "x", Mentions: []string{"bob"}})
	if edit.Text != "x" || !slices.Equal(edit.Mentions, []string{"bob"}) || edit.MentionAll {
		t.Fatalf("edit %+v", edit)
	}
}

func TestSummaryAndPins(t *testing.T) {
	now := time.Now()
	long := strings.Repeat("字", 250)
	for _, c := range []struct {
		m    chat.Message
		text string
	}{
		{chat.Message{Kind: chat.Text, Content: chat.Content{Text: long}}, strings.Repeat("字", 200)},
		{chat.Message{Kind: chat.Image, Content: chat.Content{Attachment: &chat.Attachment{Key: "app/1/k", Name: "cat.png", Caption: "my cat"}}}, "my cat"},
		{chat.Message{Kind: chat.File, Content: chat.Content{Attachment: &chat.Attachment{Key: "app/1/k", Name: "a.pdf"}}}, "a.pdf"},
		{chat.Message{Kind: chat.Custom, Content: chat.Content{Custom: &chat.CustomContent{Type: "card", Data: []byte(`{"secret":1}`), FallbackText: "[card]"}}}, "[card]"},
	} {
		if got := Preview(c.m).GetText(); got != c.text {
			t.Errorf("preview of %v: %q", c.m.Kind, got)
		}
	}
	v := chat.View{
		Conversation: chat.Conversation{ID: 1},
		Member:       chat.Membership{UserID: "u", PinnedAt: now, ClearedThrough: 3, MarkedUnread: true},
		Summary:      &chat.Summary{Last: &chat.Message{Seq: 5, Kind: chat.Text, EditedAt: now}, Mentions: 2, FirstMention: 4},
	}
	pb := Conversation(v)
	if pb.GetMembership().GetPinTime() == nil || pb.GetMembership().GetClearedThrough() != 3 || !pb.GetMembership().GetMarkedUnread() ||
		pb.GetSummary().GetUnreadMentionCount() != 2 || pb.GetSummary().GetFirstUnreadMentionSeq() != 4 ||
		pb.GetSummary().GetLastMessage().GetSeq() != 5 || !pb.GetSummary().GetLastMessage().GetEdited() {
		t.Fatalf("conversation %v", pb)
	}
	v.Summary = &chat.Summary{}
	if pb := Conversation(v); pb.GetSummary() == nil || pb.GetSummary().GetLastMessage() != nil {
		t.Fatalf("empty summary %v", pb.GetSummary())
	}
	on := Change(chat.Change{Type: chat.ChangePinned, Data: chat.ChangeData{PinnedAt: now}})
	off := Change(chat.Change{Type: chat.ChangePinned})
	other := Change(chat.Change{Type: chat.ChangeMuted})
	if !on.GetPinned() || on.GetPinTime() == nil || off.GetPinned() || off.GetPinTime() != nil || other.GetPinned() {
		t.Fatalf("changes %v %v %v", on, off, other)
	}
	if c := Change(chat.Change{Type: chat.ChangeCleared, Data: chat.ChangeData{ClearedThrough: 7}}); c.GetClearedThrough() != 7 {
		t.Fatalf("cleared %v", c)
	}
	if r := Cleared(chats.Cleared{ClearedThrough: 1, ReadSeq: 2, Unread: 3}); r.GetClearedThrough() != 1 || r.GetReadSeq() != 2 || r.GetUnreadCount() != 3 {
		t.Fatalf("cleared response %v", r)
	}
}

func TestOrder(t *testing.T) {
	if Order(chatv1.ConversationOrder_CONVERSATION_ORDER_UNSPECIFIED) != chats.ByUpdate ||
		Order(chatv1.ConversationOrder_CONVERSATION_ORDER_PINNED_FIRST) != chats.PinnedFirst ||
		Order(chatv1.ConversationOrder(300)) == chats.ByUpdate {
		t.Fatal("orders")
	}
}

func TestStreams(t *testing.T) {
	now := time.Unix(1000, 0).UTC()
	st := chat.Stream{ID: 1, ConversationID: 2, SenderID: "a", ClientMsgID: "s1", Text: "hi", NextIndex: 2, State: chat.StreamActive, Mentions: []string{"b"}, CreatedAt: now, ExpiresAt: now.Add(time.Minute)}
	pb := Streams([]chat.Stream{st})[0]
	if pb.GetStreamId() != 1 || pb.GetConversationId() != 2 || pb.GetNextIndex() != 2 || pb.GetState() != chatv1.StreamState_STREAM_STATE_ACTIVE ||
		!pb.GetExpireTime().AsTime().Equal(now.Add(time.Minute)) || !slices.Equal(pb.GetMentions(), []string{"b"}) {
		t.Fatalf("stream %v", pb)
	}
	// An ended stream expires no more.
	st.State, st.Seq = chat.StreamFinished, 9
	if pb := Stream(st); pb.GetExpireTime() != nil || pb.GetSeq() != 9 {
		t.Fatalf("finished %v", pb)
	}
	in := StreamInput(&chatv1.StartStreamRequest{ConversationId: 2, ClientMsgId: "s1", Mentions: []string{"b"}, MentionAll: true, ReplyToSeq: 3})
	if in.ConversationID != 2 || in.ClientMsgID != "s1" || !in.MentionAll || in.ReplyToSeq != 3 || len(in.Mentions) != 1 {
		t.Fatalf("input %+v", in)
	}
	if a := Appended(chats.Appended{Stream: st, Duplicate: true}); a.GetNextIndex() != 2 || !a.GetDuplicate() {
		t.Fatalf("appended %v", a)
	}
	if Index(math.MaxInt) != math.MaxInt32 {
		t.Fatal("index")
	}
}

func TestFilter(t *testing.T) {
	if Filter(&chatv1.ListConversationsRequest{}) != nil {
		t.Fatal("no filter")
	}
	if f := Filter(&chatv1.ListConversationsRequest{AttributeKey: "agent"}); f == nil || f.Key != "agent" || f.Value != "" {
		t.Fatalf("filter %+v", f)
	}
}
