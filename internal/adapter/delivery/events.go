// Package delivery carries committed messages and events to devices. The
// use cases stage them in two dove outboxes, in the transaction that
// commits them; relays then hand frames to the moor router, for devices that
// are connected, and send push notifications, for those that are not.
package delivery

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/luminyra/dove"
	"github.com/luminyra/lark/internal/application/chats"
)

// Topics of the staged events. Message, receipt and change events go to
// the delivery outbox; notifications and their retries to the push outbox,
// so that a slow push service never holds up frames.
const (
	TopicMessage   = "lark.message"
	TopicReceipt   = "lark.receipt"
	TopicChange    = "lark.change"
	TopicNotify    = "lark.notify"
	TopicPushRetry = "lark.push.retry"
)

// Events implements chats.Events by staging each event in an outbox, in
// the transaction of its context. Every event is keyed by its
// conversation, so that relays forward a conversation's events in the
// order they were staged, which, since the use cases lock the conversation
// while they stage, is the order of their sequence numbers.
type Events struct {
	// Frames stages frames for connected devices, such as an
	// outbox.Outbox's TxPublisher.
	Frames dove.Publisher
	// Pushes stages push notifications.
	Pushes dove.Publisher
}

var _ chats.Events = Events{}

func key(conversation int64) string { return "c:" + strconv.FormatInt(conversation, 10) }

func stage(ctx context.Context, p dove.Publisher, topic string, conversation int64, v any) error {
	payload, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return p.Publish(ctx, dove.Message{
		Topic: topic, Key: key(conversation), Payload: payload,
		Headers: map[string]string{dove.HeaderContentType: "application/json"},
	})
}

func (e Events) Message(ctx context.Context, m chats.MessageEvent) error {
	return stage(ctx, e.Frames, TopicMessage, m.Message.ConversationID, m)
}

func (e Events) Receipt(ctx context.Context, r chats.ReceiptEvent) error {
	return stage(ctx, e.Frames, TopicReceipt, r.ConversationID, r)
}

func (e Events) Changes(ctx context.Context, c chats.ChangeEvent) error {
	return stage(ctx, e.Frames, TopicChange, c.ConversationID, c)
}

func (e Events) Notify(ctx context.Context, n chats.NotifyEvent) error {
	return stage(ctx, e.Pushes, TopicNotify, n.ConversationID, n)
}
