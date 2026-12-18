package delivery

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/luminyra/dove"
	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/lark/internal/adapter/meter"
	"github.com/luminyra/lark/internal/adapter/wire"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/moor"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Router delivers frames to connections anywhere in the cluster, as
// *moor.Router does: Deliver looks up the targets' routes, DeliverRoutes
// takes routes the caller looked up.
type Router interface {
	Deliver(ctx context.Context, f moor.Frame, targets ...moor.Target) error
	DeliverRoutes(ctx context.Context, f moor.Frame, routes []moor.Route, targets ...moor.Target) error
}

// Locator finds the connections of users, as moor.Locator does.
type Locator interface {
	Lookup(ctx context.Context, users ...string) ([]moor.Route, error)
}

// Members reads the members of a conversation, as the store does.
type Members interface {
	Members(ctx context.Context, conversation int64) ([]chat.Membership, error)
}

// DefaultFullPushLimit is the largest group whose members get every
// message in full.
const DefaultFullPushLimit = 200

// batch bounds the users of one call to the router, which looks up all
// their routes at once.
const batch = 500

// Frames is the publisher of the delivery outbox's relay: it turns staged
// events into frames and hands them to the moor router.
//
// A message's recipients are looked up once: their routes both carry the
// frame, with DeliverRoutes, and tell which sessions have the app in the
// foreground, which the message's push notification, staged in the push
// outbox, then skips.
//
// Delivery is at most once per relayed event, as moor's is, and a relay
// may forward an event again after a crash: clients drop a message whose
// seq they have and fill gaps with PullMessages.
type Frames struct {
	Router  Router
	Locator Locator
	Members Members
	// Stage stages a push notification in the push outbox, in a
	// transaction of its own.
	Stage func(ctx context.Context, msg dove.Message) error
	// FullPushLimit is the largest group whose members get MessagePush
	// frames; the members of a larger one get a ConversationNotice with the
	// new max_seq and pull. Zero means DefaultFullPushLimit.
	FullPushLimit int
	Metrics       *meter.Metrics
}

var _ dove.Publisher = (*Frames)(nil)

// Publish delivers each message. An event that cannot be decoded is
// permanent, and the relay keeps it as a dead letter; a failure to read the
// members or reach NATS is retried.
func (f *Frames) Publish(ctx context.Context, msgs ...dove.Message) error {
	for _, msg := range msgs {
		var err error
		switch msg.Topic {
		case TopicMessage:
			err = f.message(ctx, msg.Payload)
		case TopicReceipt:
			err = f.receipt(ctx, msg.Payload)
		case TopicChange:
			err = f.change(ctx, msg.Payload)
		case TopicStream:
			err = f.stream(ctx, msg.Payload)
		default:
			err = dove.Permanent(fmt.Errorf("delivery: unknown topic %q", msg.Topic))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func decode[T any](payload []byte) (T, error) {
	var v T
	if err := json.Unmarshal(payload, &v); err != nil {
		return v, dove.Permanent(fmt.Errorf("delivery: %w", err))
	}
	return v, nil
}

// Frame returns a push frame of a command.
func Frame(command chatv1.Command, m proto.Message) (moor.Frame, error) {
	if command < 0 {
		return moor.Frame{}, dove.Permanent(fmt.Errorf("delivery: command %d is negative", command))
	}
	payload, err := proto.Marshal(m)
	if err != nil {
		return moor.Frame{}, dove.Permanent(err)
	}
	return moor.Frame{Kind: moor.KindPush, Command: uint32(command), Payload: payload}, nil
}

// targets addresses users of app, leaving out the session of one of
// them.
func targets(app string, users []string, user, session string) []moor.Target {
	out := make([]moor.Target, 0, len(users))
	for _, u := range users {
		t := moor.Target{User: RouteUser(app, u)}
		if u == user {
			t.Except = session
		}
		out = append(out, t)
	}
	return out
}

func (f *Frames) deliver(ctx context.Context, name string, frame moor.Frame, ts []moor.Target) error {
	for chunk := range slices.Chunk(ts, batch) {
		err := f.Router.Deliver(ctx, frame, chunk...)
		f.Metrics.Fanout(ctx, name, len(chunk), err)
		if err != nil {
			return err
		}
	}
	return nil
}

func (f *Frames) message(ctx context.Context, payload []byte) error {
	e, err := decode[chats.MessageEvent](payload)
	if err != nil {
		return err
	}
	members, err := f.Members.Members(ctx, e.Message.ConversationID)
	if err != nil {
		return err
	}
	users := make([]string, 0, len(members)+len(e.Also))
	// blind are the members who cannot read the message an edit changes,
	// having joined after it or cleared it: they get the edit without its
	// text.
	var blind []string
	for _, m := range members {
		// The members are read as the relay forwards the message: one who
		// joined since, or cleared it meanwhile, gets nothing from before.
		floor := m.Floor()
		switch {
		case floor > e.Message.Seq:
		case e.Message.Kind == chat.Edit && e.Message.TargetSeq < floor:
			blind = append(blind, m.UserID)
		default:
			users = append(users, m.UserID)
		}
	}
	large := len(members) > cmp.Or(f.FullPushLimit, DefaultFullPushLimit)
	if large {
		// A notice tells nothing of the edit.
		users, blind = append(users, blind...), nil
	}
	users = append(users, e.Also...)
	slices.Sort(users)
	users = slices.Compact(users)
	// One the event names besides gets one frame, the full one.
	blind = slices.DeleteFunc(blind, func(u string) bool { _, found := slices.BinarySearch(users, u); return found })
	if len(users) == 0 && len(blind) == 0 {
		return nil
	}
	var foreground []Session
	for _, group := range []struct {
		users []string
		seen  chat.Message
	}{{users, e.Message}, {blind, e.Message.SeenFrom(e.Message.TargetSeq + 1)}} {
		if len(group.users) == 0 {
			continue
		}
		var frame moor.Frame
		name := "message"
		if large {
			name = "notice"
			frame, err = Frame(chatv1.Command_COMMAND_CONVERSATION_NOTICE, &chatv1.ConversationNotice{
				ConversationId: e.Message.ConversationID, MaxSeq: e.Message.Seq, SenderId: e.Message.SenderID,
			})
		} else {
			frame, err = Frame(chatv1.Command_COMMAND_MESSAGE_PUSH, &chatv1.MessagePush{Message: wire.Message(group.seen), ConversationType: chatv1.ConversationType(e.Type)})
		}
		if err != nil {
			return err
		}
		seen, err := f.fanout(ctx, e, name, frame, group.users)
		if err != nil {
			return err
		}
		foreground = append(foreground, seen...)
	}
	if e.Notify == nil || f.Stage == nil {
		return nil
	}
	msg, err := event(TopicNotify, e.Message.ConversationID, notice{NotifyEvent: *e.Notify, Foreground: foreground})
	if err != nil {
		return err
	}
	return f.Stage(ctx, msg)
}

// fanout delivers the frame of message e to the sessions of users, but
// the one that sent it, and returns the sessions in the foreground.
func (f *Frames) fanout(ctx context.Context, e chats.MessageEvent, name string, frame moor.Frame, users []string) ([]Session, error) {
	var foreground []Session
	prefix := RouteUser(e.App, "")
	for chunk := range slices.Chunk(targets(e.App, users, e.Message.SenderID, e.Session), batch) {
		keys := make([]string, len(chunk))
		for i, t := range chunk {
			keys[i] = t.User
		}
		routes, err := f.Locator.Lookup(ctx, keys...)
		if err == nil {
			err = f.Router.DeliverRoutes(ctx, frame, routes, chunk...)
		}
		f.Metrics.Fanout(ctx, name, len(chunk), err)
		if err != nil {
			return nil, err
		}
		for _, r := range routes {
			if user, ok := strings.CutPrefix(r.User, prefix); ok && !r.Background {
				foreground = append(foreground, Session{User: user, Session: r.Session})
			}
		}
	}
	return foreground, nil
}

func (f *Frames) receipt(ctx context.Context, payload []byte) error {
	e, err := decode[chats.ReceiptEvent](payload)
	if err != nil {
		return err
	}
	members, err := f.Members.Members(ctx, e.ConversationID)
	if err != nil {
		return err
	}
	var users []string
	for _, m := range members {
		if m.UserID != e.UserID {
			users = append(users, m.UserID)
		}
	}
	if len(users) == 0 {
		return nil
	}
	frame, err := Frame(chatv1.Command_COMMAND_READ_RECEIPT, &chatv1.ReadReceipt{
		ConversationId: e.ConversationID, UserId: e.UserID, ReadSeq: e.ReadSeq, ReadTime: timestamppb.New(e.At),
	})
	if err != nil {
		return err
	}
	return f.deliver(ctx, "receipt", frame, targets(e.App, users, "", ""))
}

func (f *Frames) change(ctx context.Context, payload []byte) error {
	e, err := decode[chats.ChangeEvent](payload)
	if err != nil {
		return err
	}
	if len(e.Users) == 0 {
		return nil
	}
	frame, err := Frame(chatv1.Command_COMMAND_CHANGE_NOTICE, &chatv1.ChangeNotice{
		ConversationId: e.ConversationID, Type: chatv1.ChangeType(e.Type),
	})
	if err != nil {
		return err
	}
	return f.deliver(ctx, "change", frame, targets(e.App, e.Users, e.Actor, e.Session))
}

// stream delivers a stream's delta, or its start or end, to the members'
// connections but the session it came from. Deltas go to conversations up
// to FullPushLimit members alone, as typing notices do: the members of a
// larger one hear that a stream started and ended, and read its text when
// they show it.
func (f *Frames) stream(ctx context.Context, payload []byte) error {
	e, err := decode[chats.StreamEvent](payload)
	if err != nil {
		return err
	}
	members, err := f.Members.Members(ctx, e.Stream.ConversationID)
	if err != nil {
		return err
	}
	if e.Delta != nil && len(members) > cmp.Or(f.FullPushLimit, DefaultFullPushLimit) {
		return nil
	}
	users := make([]string, len(members))
	for i, m := range members {
		users[i] = m.UserID
	}
	if len(users) == 0 {
		return nil
	}
	var frame moor.Frame
	name := "stream"
	if d := e.Delta; d != nil {
		name = "delta"
		frame, err = Frame(chatv1.Command_COMMAND_STREAM_DELTA, &chatv1.StreamDelta{
			ConversationId: e.Stream.ConversationID, StreamId: e.Stream.ID, SenderId: e.Stream.SenderID,
			Index: wire.Index(d.Index), Text: d.Text, Replace: d.Replace, ExpireTime: wire.Timestamp(e.Stream.ExpiresAt),
		})
	} else {
		frame, err = Frame(chatv1.Command_COMMAND_STREAM_NOTICE, &chatv1.StreamNotice{Stream: wire.Stream(e.Stream)})
	}
	if err != nil {
		return err
	}
	return f.deliver(ctx, name, frame, targets(e.App, users, e.Stream.SenderID, e.Session))
}

// Typing implements chats.Typing: typing notices are not stored, so they
// go to the router at once, at most once.
type Typing struct {
	Router  Router
	Metrics *meter.Metrics
}

var _ chats.Typing = Typing{}

func (t Typing) Typing(ctx context.Context, e chats.TypingEvent) error {
	notice := &chatv1.TypingNotice{ConversationId: e.ConversationID, UserId: e.UserID, Typing: e.Typing}
	if e.Typing {
		notice.ExpireTime = timestamppb.New(e.Expires)
	}
	frame, err := Frame(chatv1.Command_COMMAND_TYPING_NOTICE, notice)
	if err != nil {
		return err
	}
	err = t.Router.Deliver(ctx, frame, targets(e.App, e.Users, e.UserID, e.Session)...)
	t.Metrics.Fanout(ctx, "typing", len(e.Users), err)
	return err
}
