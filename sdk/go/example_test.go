package lark_test

import (
	"context"
	"fmt"
	"log"

	lark "github.com/luminyra/lark/sdk/go"
)

// A backend answers in a conversation as an agent of app-1, with the
// identity secret it shares with lark.
func Example() {
	client, err := lark.Dial(lark.ClientConfig{
		Address:        "lark:9090",
		IdentitySecret: "c2VjcmV0LW9mLWF0LWxlYXN0LTMyLWJ5dGVzLWxvbmctMTIzNA",
		Insecure:       true,
	})
	if err != nil {
		log.Fatal(err)
	}
	defer client.Close()

	ctx := lark.As(context.Background(), lark.Caller{App: "app-1", User: "agent:helper"})
	_ = func() error {
		_, _, err := client.SendText(ctx, lark.Text{ConversationID: 7340, ClientMsgID: "reply-12", Text: "Here is the summary.", ReplyToSeq: 12})
		return err
	}
	fmt.Println(lark.Subjects("", "app-1"))
	// Output: lark.events.app-1.>
}
