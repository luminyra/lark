//go:build integration

package chats_test

import (
	"fmt"
	"strconv"
	"testing"

	"github.com/luminyra/lark/internal/adapter/persistence"
	"github.com/luminyra/lark/internal/adapter/persistence/dbtest"
	"github.com/luminyra/lark/internal/application/chats"
)

// samples are texts of the lengths people send.
var samples = []string{
	"好的",
	"明天上午十点我们在三楼会议室讨论数据库迁移的计划，请大家提前准备好材料。",
	"Can someone review the deployment checklist before we ship it on Friday?",
	"The staging queries are slow again, 我看了一下慢查询日志，主要是缺少索引。",
}

// BenchmarkSend measures a send, one at a time and from eight conversations
// at once, with search off and on.
func BenchmarkSend(b *testing.B) {
	for _, search := range []bool{false, true} {
		b.Run("search="+strconv.FormatBool(search), func(b *testing.B) {
			ev := &events{f: &injector{}}
			svc, err := chats.New(chats.Options{
				Store: persistence.New(dbtest.DB(b), persistence.Indexed(search)), IDs: &ids{f: ev.f}, Events: ev,
			})
			if err != nil {
				b.Fatal(err)
			}
			const conversations = 8
			var at [conversations]int64
			for i := range at {
				v, err := svc.CreateDirect(b.Context(), caller("alice"), "peer"+strconv.Itoa(i))
				if err != nil {
					b.Fatal(err)
				}
				at[i] = v.Conversation.ID
			}
			n := 0
			for b.Loop() {
				n++
				_, _, err := svc.Send(b.Context(), caller("alice"), chats.SendInput{
					ConversationID: at[n%conversations], Draft: text("m"+strconv.Itoa(n), fmt.Sprintf("%s %d", samples[n%len(samples)], n)),
				})
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
