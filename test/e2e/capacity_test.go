//go:build integration

package e2e

import (
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/moor"
	"google.golang.org/protobuf/proto"
)

// TestCapacityAroundFullPushLimit sends to groups of 199, 200, 201 and 500
// members around delivery.full_push_limit, 200: up to it online members
// get every message, above it a notice of each. Every online device must
// see each message once, and a device that was away must pull them all
// back without a gap or a repeat. It logs the P50, P95 and P99 of the send
// acknowledgement and of the time until the online devices see a message;
// it asserts no times, which depend on the machine.
func TestCapacityAroundFullPushLimit(t *testing.T) {
	const (
		online   = 20
		messages = 30
	)
	for _, size := range []int{199, 200, 201, 500} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			e := start(t, settings{maxMembers: 500})
			members := make([]string, size-1)
			for i := range members {
				members[i] = fmt.Sprintf("m%03d", i)
			}
			var g chatv1.Conversation
			// By the app's backend, which may add as many as it likes.
			admin, ctx := e.admin(appID, "")
			made, err := admin.CreateGroup(ctx, &chatv1.AdminServiceCreateGroupRequest{OwnerId: "owner", Name: "Load", MemberIds: members})
			if err != nil {
				t.Fatal(err)
			}
			proto.Merge(&g, made.GetConversation())
			id := g.GetConversationId()
			if int(g.GetMemberCount()) != size {
				t.Fatalf("%d members", g.GetMemberCount())
			}
			notices := size > 200

			type seen struct {
				seq    int64
				notice bool
				at     time.Time
			}
			var mu sync.Mutex
			got := make(map[string][]seen, online)
			var wg sync.WaitGroup
			done := make(chan struct{})
			for _, user := range members[:online] {
				c := e.connect(user, "s-"+user)
				wg.Go(func() {
					for {
						select {
						case f, ok := <-c.frames:
							if !ok {
								return
							}
							seq := frameSeq(t, f, id)
							if seq == 0 {
								continue
							}
							mu.Lock()
							got[user] = append(got[user], seen{seq, f.Command == uint32(chatv1.Command_COMMAND_CONVERSATION_NOTICE), time.Now()})
							mu.Unlock()
						case <-done:
							return
						}
					}
				})
			}

			sent := make(map[int64]time.Time, messages)
			acks := make([]time.Duration, 0, messages)
			for i := range messages {
				start := time.Now()
				m := e.send("owner", "s-owner", id, fmt.Sprint("load-", i), "load")
				acks = append(acks, time.Since(start))
				sent[m.GetSeq()] = start
			}
			// Wait until every online device saw the last message.
			last := int64(messages + 1)
			deadline := time.Now().Add(10 * time.Second)
			for {
				mu.Lock()
				all := true
				for _, user := range members[:online] {
					s := got[user]
					if len(s) == 0 || s[len(s)-1].seq < last {
						all = false
					}
				}
				mu.Unlock()
				if all {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("online devices did not see every message")
				}
				time.Sleep(10 * time.Millisecond)
			}
			close(done)
			wg.Wait()

			var visible []time.Duration
			for user, s := range got {
				var seqs []int64
				for _, x := range s {
					if x.notice != notices {
						t.Fatalf("%s got notice=%v at %d members", user, x.notice, size)
					}
					if start, ok := sent[x.seq]; ok {
						seqs = append(seqs, x.seq)
						visible = append(visible, x.at.Sub(start))
					}
				}
				// Each message once, in order: no gap, no repeat.
				for i, seq := range seqs {
					if seq != int64(i+2) {
						t.Fatalf("%s saw %v", user, seqs)
					}
				}
				if len(seqs) != messages {
					t.Fatalf("%s saw %d of %d", user, len(seqs), messages)
				}
			}
			// A device that was away pulls everything back.
			away := members[len(members)-1]
			var page chatv1.PullMessagesResponse
			e.must(away, "s-away", chatv1.Command_COMMAND_PULL_MESSAGES, &chatv1.PullMessagesRequest{ConversationId: id, FromSeq: 1, Limit: 200}, &page)
			if len(page.GetMessages()) != messages+1 {
				t.Fatalf("pulled %d", len(page.GetMessages()))
			}
			for i, m := range page.GetMessages() {
				if m.GetSeq() != int64(i+1) {
					t.Fatalf("pulled seq %d at %d", m.GetSeq(), i)
				}
			}
			kind := "message"
			if notices {
				kind = "notice"
			}
			t.Logf("members=%d push=%s ack p50=%v p95=%v p99=%v visible p50=%v p95=%v p99=%v (%d online, %d messages)",
				size, kind, pct(acks, 50), pct(acks, 95), pct(acks, 99), pct(visible, 50), pct(visible, 95), pct(visible, 99), online, messages)
		})
	}
}

// frameSeq returns the seq a push frame of conversation id tells of: the
// message's, or the notice's max_seq; 0 for other frames.
func frameSeq(t *testing.T, f moor.Frame, id int64) int64 {
	if f.Kind != moor.KindPush {
		return 0
	}
	switch chatv1.Command(f.Command) {
	case chatv1.Command_COMMAND_MESSAGE_PUSH:
		var p chatv1.MessagePush
		if err := proto.Unmarshal(f.Payload, &p); err != nil {
			t.Error(err)
			return 0
		}
		if p.GetMessage().GetConversationId() == id {
			return p.GetMessage().GetSeq()
		}
	case chatv1.Command_COMMAND_CONVERSATION_NOTICE:
		var n chatv1.ConversationNotice
		if err := proto.Unmarshal(f.Payload, &n); err != nil {
			t.Error(err)
			return 0
		}
		if n.GetConversationId() == id {
			return n.GetMaxSeq()
		}
	}
	return 0
}

// pct returns the p-th percentile of ds, by nearest rank.
func pct(ds []time.Duration, p int) time.Duration {
	if len(ds) == 0 {
		return 0
	}
	s := slices.Clone(ds)
	slices.Sort(s)
	i := (len(s)*p + 99) / 100
	return s[max(i, 1)-1]
}
