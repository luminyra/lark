//go:build integration

package chats_test

import (
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/lark/internal/adapter/persistence"
	"github.com/luminyra/lark/internal/adapter/persistence/dbtest"
	"github.com/luminyra/lark/internal/application/chats"
)

// TestSearchScale indexes LARK_SCALE messages in 1,000 conversations, one
// of which holds a tenth of them, and logs how long indexing, searches and
// sends take. alice is in 200 of the conversations. It asserts no times,
// which depend on the machine, and is skipped without LARK_SCALE.
func TestSearchScale(t *testing.T) {
	scale, _ := strconv.Atoi(os.Getenv("LARK_SCALE"))
	if scale == 0 {
		t.Skip("set LARK_SCALE to a number of messages")
	}
	ctx := t.Context()
	db := dbtest.DB(t)
	for _, stmt := range []string{
		`INSERT INTO conversations (id, app_id, type, name, max_seq, msg_count, member_count, created_at, updated_at)
			SELECT c, 'app', 2, 'g', 0, 0, 1, now(), now() FROM generate_series(1, 1000) c`,
		`INSERT INTO members (conversation_id, user_id, app_id, role, joined_at)
			SELECT c, 'alice', 'app', 1, now() FROM generate_series(1, 200) c`,
		// Each tenth message goes to conversation 1, the rest to all in turn.
		`INSERT INTO messages (conversation_id, seq, id, sender_id, kind, content, msg_count, created_at)
			SELECT c, row_number() OVER (PARTITION BY c ORDER BY i), i, 'bob', 1, jsonb_build_object('text',
				(ARRAY['好的，收到', '明天上午十点我们在三楼会议室讨论数据库迁移的计划，请大家提前准备好材料。',
					'Can someone review the deployment checklist before we ship it on Friday?',
					'The staging queries are slow again, 我看了一下慢查询日志，主要是缺少索引。'])[1 + i % 4] || ' ticket' || i % 5000), 1, now()
			FROM (SELECT i, CASE WHEN i % 10 = 0 THEN 1 ELSE 1 + i % 1000 END c FROM generate_series(1, @n) i) s`,
		`UPDATE conversations SET max_seq = (SELECT coalesce(max(seq), 0) FROM messages WHERE conversation_id = conversations.id)`,
	} {
		if _, err := db.Exec(ctx, stmt, cask.Args{"n": scale}); err != nil {
			t.Fatal(err)
		}
	}
	ev := &events{f: &injector{}}
	off, err := chats.New(chats.Options{Store: persistence.New(db), IDs: &ids{f: ev.f, last: int64(scale)}, Events: ev})
	if err != nil {
		t.Fatal(err)
	}
	svc, err := chats.New(chats.Options{
		Store: persistence.New(db, persistence.Indexed(true)), IDs: &ids{f: ev.f, last: int64(10 * scale)}, Events: ev,
		Search: chats.SearchRules{Enabled: true, Timeout: time.Minute},
	})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	for {
		n, err := svc.IndexMessages(ctx, 500)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
	}
	t.Logf("indexed %d messages in %v", scale, time.Since(start).Round(time.Millisecond))
	if _, err := db.Exec(ctx, "ANALYZE messages, members"); err != nil {
		t.Fatal(err)
	}
	measure := func(name string, n int, op func(i int) error) {
		t.Helper()
		took := make([]time.Duration, n)
		for i := range took {
			start := time.Now()
			if err := op(i); err != nil {
				t.Fatal(name, err)
			}
			took[i] = time.Since(start)
		}
		slices.Sort(took)
		t.Logf("%-44s p50 %8v  p95 %8v  p99 %8v", name, took[n/2].Round(10*time.Microsecond), took[n*95/100].Round(10*time.Microsecond), took[n*99/100].Round(10*time.Microsecond))
	}
	for _, q := range []struct {
		name string
		in   chats.SearchInput
	}{
		{"every conversation, a common word", chats.SearchInput{Query: "数据库"}},
		{"every conversation, a common character", chats.SearchInput{Query: "的"}},
		{"every conversation, two words", chats.SearchInput{Query: "deployment friday"}},
		{"every conversation, a rare word", chats.SearchInput{Query: "ticket4321"}},
		{"every conversation, no match", chats.SearchInput{Query: "没有这个词"}},
		{"one long conversation, a common word", chats.SearchInput{Query: "索引", ConversationID: 1}},
		{"one long conversation, a rare word", chats.SearchInput{Query: "ticket4320", ConversationID: 1}},
		{"one short conversation, a common word", chats.SearchInput{Query: "数据库", ConversationID: 102}},
	} {
		measure(q.name, 40, func(int) error { _, _, err := svc.Search(ctx, caller("alice"), q.in); return err })
	}
	// Turn about, so that what else the machine does slows both alike.
	for i, s := range []*chats.Service{off, svc, off, svc} {
		measure("send, search "+[]string{"off", "on"}[i%2], 1000, func(n int) error {
			_, _, err := s.Send(ctx, caller("alice"), chats.SendInput{
				ConversationID: int64(1 + n%200), Draft: text(strconv.Itoa(i)+"-"+strconv.Itoa(n), samples[n%len(samples)]+" "+strconv.Itoa(n)),
			})
			return err
		})
	}
}
