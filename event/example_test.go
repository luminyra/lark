package event_test

import (
	"context"
	"fmt"

	"github.com/luminyra/lark/event"
)

// A backend that forwards messages which mention an agent hands each event
// to Handlers. The ID comes from the NATS message's Dove-Id header.
func ExampleHandlers() {
	h := event.Handlers{
		Message: func(_ context.Context, m event.Message[event.MessageData]) error {
			d := m.Data
			fmt.Printf("%s: %s said %q at seq %d of conversation %d\n", m.ID, d.SenderID, d.Content.Text, d.Seq, d.ConversationID)
			return nil
		},
	}
	body := []byte(`{"type":"message.created","timestamp":"2026-12-15T09:30:00Z","data":{
		"appId":"app-1","conversationId":"7340","conversationType":"group","seq":"12","messageId":"7351",
		"senderId":"ada","kind":"text","clientMsgId":"c-1","createdAt":"2026-12-15T09:30:00Z","content":{"text":"@helper summarize"}}}`)
	if err := h.Handle(context.Background(), "0193f6a4-…", body); err != nil {
		fmt.Println(err)
	}
	// Output: 0193f6a4-…: ada said "@helper summarize" at seq 12 of conversation 7340
}

func ExampleSubjects() {
	fmt.Println(event.Subjects("", "app-1"))
	fmt.Println(event.Subject("", "app-1", event.MessageCreated))
	// Output:
	// lark.events.app-1.>
	// lark.events.app-1.message.created
}
