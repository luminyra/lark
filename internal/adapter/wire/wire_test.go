package wire

import (
	"math"
	"slices"
	"testing"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/lark/internal/domain/chat"
)

func TestCount32(t *testing.T) {
	for n, want := range map[int]int32{-1: 0, 0: 0, 7: 7, math.MaxInt32: math.MaxInt32, math.MaxInt32 + 1: math.MaxInt32} {
		if got := count32(n); got != want {
			t.Fatalf("count32(%d) = %d, want %d", n, got, want)
		}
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
