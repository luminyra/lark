// Package delivery carries committed messages and events to devices. The
// use cases stage them in the delivery outbox, in the transaction that
// commits them; its relay hands frames to the moor router, for devices
// that are connected, and stages push notifications in the push outbox,
// for those that are not, whose relay sends them.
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
	TopicStream    = "lark.stream"
	TopicNotify    = "lark.notify"
	TopicPushRetry = "lark.push.retry"
)

// RouteUser is moor's user of a user of an app, the key that pier
// registers their connections under: the app and the user, joined by a
// colon.
func RouteUser(app, user string) string { return app + ":" + user }

// Events implements chats.Events by staging each event in the delivery
// outbox, in the transaction of its context. Every event is keyed by its
// conversation, so that the relay forwards a conversation's events in the
// order they were staged, which, since the use cases lock the conversation
// while they stage, is the order of their sequence numbers.
//
// Once the transaction commits, the outbox's relay on this replica is
// woken, so that it forwards the events at once instead of at its next
// poll.
type Events struct {
	// Frames stages frames for connected devices, such as an
	// outbox.Outbox's TxPublisher.
	Frames dove.Publisher
	// AfterCommit runs fn once the transaction of ctx commits, as cask's
	// DB.AfterCommit does. Nil wakes no relay.
	AfterCommit func(ctx context.Context, fn func(context.Context))
	// Wake wakes the relay of the delivery outbox, as outbox.Outbox's Wake
	// does. Nil wakes none.
	Wake func()
}

var _ chats.Events = Events{}

func key(conversation int64) string { return "c:" + strconv.FormatInt(conversation, 10) }

// event is a staged event of a conversation.
func event(topic string, conversation int64, v any) (dove.Message, error) {
	payload, err := json.Marshal(v)
	if err != nil {
		return dove.Message{}, err
	}
	return dove.Message{
		Topic: topic, Key: key(conversation), Payload: payload,
		Headers: map[string]string{dove.HeaderContentType: "application/json"},
	}, nil
}

func (e Events) stage(ctx context.Context, topic string, conversation int64, v any) error {
	msg, err := event(topic, conversation, v)
	if err != nil {
		return err
	}
	if err := e.Frames.Publish(ctx, msg); err != nil {
		return err
	}
	if e.AfterCommit != nil && e.Wake != nil {
		e.AfterCommit(ctx, func(context.Context) { e.Wake() })
	}
	return nil
}

func (e Events) Message(ctx context.Context, m chats.MessageEvent) error {
	return e.stage(ctx, TopicMessage, m.Message.ConversationID, m)
}

func (e Events) Receipt(ctx context.Context, r chats.ReceiptEvent) error {
	return e.stage(ctx, TopicReceipt, r.ConversationID, r)
}

func (e Events) Changes(ctx context.Context, c chats.ChangeEvent) error {
	return e.stage(ctx, TopicChange, c.ConversationID, c)
}

// Stream stages a stream's frames in the lane of its conversation, so that
// its deltas, its end and the message that finishing it posts reach each
// device in the order they committed.
func (e Events) Stream(ctx context.Context, s chats.StreamEvent) error {
	return e.stage(ctx, TopicStream, s.Stream.ConversationID, s)
}
