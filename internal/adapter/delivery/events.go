// Package delivery carries committed messages and events to devices. The
// use cases raise them in the command that commits them, and
// writsql's Outbox sink, with Map, stages them in the delivery outbox in
// the command's transaction; its relay hands frames to the moor router, for devices
// that are connected, and stages push notifications in the push outbox,
// for those that are not, whose relay sends them.
package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/luminyra/dove"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/writ"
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

// Events implements chats.Events by raising each event as a Staged event in the
// command of its context, which a writsql.Outbox sink with Map stages in
// the delivery outbox, in the command's transaction, and whose relay on
// this replica it wakes once that commits, so that the relay forwards the
// frames at once instead of at its next poll. Every frame is keyed by its
// conversation, so that the relay forwards a conversation's frames in the
// order they were staged, which, since the use cases lock the conversation
// while they stage, is the order of their sequence numbers.
//
// An event raised outside a command, whose context collects no events,
// fails with ErrNoCommand rather than being lost.
type Events struct{}

var _ chats.Events = Events{}

// ErrNoCommand reports an event to deliver raised outside a command that
// stages events.
var ErrNoCommand = errors.New("delivery: an event to deliver raised outside a command")

// EventStaged names a Staged event.
const EventStaged = "delivery.staged"

// Staged is an event to stage in the delivery outbox: the message, whose
// ID and time the outbox stamps.
type Staged struct {
	writ.EventMeta
	Message dove.Message
}

// Map is the writsql.Mapper of the delivery outbox: the message of a
// Staged event, and none for any other event.
func Map(_ context.Context, e writ.Event) ([]dove.Message, error) {
	if f, ok := e.(*Staged); ok {
		return []dove.Message{f.Message}, nil
	}
	return nil, nil
}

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

func (Events) stage(ctx context.Context, topic string, conversation int64, v any) error {
	if !writ.Collecting(ctx) {
		return ErrNoCommand
	}
	msg, err := event(topic, conversation, v)
	if err != nil {
		return err
	}
	writ.Raise(ctx, &Staged{Name: EventStaged, Aggregate: strconv.FormatInt(conversation, 10), Message: msg})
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
