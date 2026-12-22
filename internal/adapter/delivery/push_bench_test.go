//go:build integration

package delivery

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"testing"

	"github.com/luminyra/beam"
	"github.com/luminyra/cask"
	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/dove"
	"github.com/luminyra/lark/internal/adapter/persistence"
	"github.com/luminyra/lark/internal/adapter/persistence/migrations"
	"github.com/luminyra/lark/internal/adapter/ward"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
)

// tokens are the push tokens of the first users of a group, named u1, u2, …
type tokens int

func (n tokens) Get(_ context.Context, _, user string) ([]ward.Target, error) {
	if i, _ := strconv.Atoi(strings.TrimPrefix(user, "u")); i > int(n) {
		return nil, nil
	}
	return []ward.Target{{SessionID: "s", Provider: "fcm", Token: user}}, nil
}

func (tokens) Forget(context.Context, string, string) error { return nil }

type sent struct{}

func (sent) Send(_ context.Context, _ beam.Notification, targets ...beam.Target) beam.Results {
	out := make(beam.Results, len(targets))
	for i, t := range targets {
		out[i] = beam.Result{Target: t, Status: beam.Sent}
	}
	return out
}

// BenchmarkPushGroup notifies the members of a group, each in 100
// conversations, of whom some have a device to notify.
func BenchmarkPushGroup(b *testing.B) {
	db := casktest.Open(b, "LARK_TEST_DATABASE_URL", migrations.FS)
	const others = 99
	for i, size := range []int{200, 1000} {
		app, base := "app"+strconv.Itoa(size), int64(i+1)*1000
		for _, stmt := range []string{
			`INSERT INTO conversations (id, app_id, type, name, max_seq, msg_count, member_count, created_at, updated_at)
				SELECT @base + c, @app, 2, 'g', 50, 50, @size, now(), now() FROM generate_series(0, @others) c`,
			`INSERT INTO members (conversation_id, user_id, app_id, role, read_count, joined_at)
				SELECT @base + c, 'u' || u, @app, 1, u % 50, now() FROM generate_series(0, @others) c, generate_series(1, @size) u`,
		} {
			if _, err := db.Exec(b.Context(), stmt, cask.Args{"base": base, "app": app, "size": size, "others": others}); err != nil {
				b.Fatal(err)
			}
		}
	}
	if _, err := db.Exec(b.Context(), "ANALYZE conversations, members"); err != nil {
		b.Fatal(err)
	}
	for i, size := range []int{200, 1000} {
		app := "app" + strconv.Itoa(size)
		for _, percent := range []int{100, 50, 10, 0} {
			b.Run(fmt.Sprintf("members=%d/reachable=%d%%", size, percent), func(b *testing.B) {
				p := &Push{Store: persistence.New(db), Targets: tokens(size * percent / 100), Senders: map[string]Sender{app: sent{}}, Logger: slog.New(slog.DiscardHandler)}
				e := chats.NotifyEvent{App: app, ConversationID: int64(i+1) * 1000, Seq: 50, SenderID: "none", Kind: chat.Text, Preview: "hi"}
				payload, err := json.Marshal(notice{NotifyEvent: e})
				if err != nil {
					b.Fatal(err)
				}
				for b.Loop() {
					if err := p.Publish(b.Context(), dove.Message{Topic: TopicNotify, Payload: payload}); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
