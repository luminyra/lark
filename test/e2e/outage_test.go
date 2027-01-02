//go:build integration

package e2e

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/lark/event"
	"google.golang.org/protobuf/proto"
)

// relay is the way to NATS, which the test can cut.
type relay struct {
	addr, to string

	mu       sync.Mutex
	listener net.Listener
	conns    []net.Conn
}

// newRelay returns a relay that is cut at first.
func newRelay(t *testing.T) *relay {
	t.Helper()
	l, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r := &relay{addr: l.Addr().String()}
	_ = l.Close()
	t.Cleanup(r.cut)
	return r
}

func (r *relay) open(t *testing.T) {
	t.Helper()
	ctx := t.Context()
	l, err := new(net.ListenConfig).Listen(ctx, "tcp", r.addr)
	if err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.listener = l
	r.mu.Unlock()
	go func() {
		for {
			in, err := l.Accept()
			if err != nil {
				return
			}
			out, err := new(net.Dialer).DialContext(ctx, "tcp", r.to)
			if err != nil {
				_ = in.Close()
				return
			}
			r.mu.Lock()
			r.conns = append(r.conns, in, out)
			r.mu.Unlock()
			go func() { _, _ = io.Copy(in, out); _ = in.Close() }()
			go func() { _, _ = io.Copy(out, in); _ = out.Close() }()
		}
	}()
}

func (r *relay) cut() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.listener != nil {
		_ = r.listener.Close()
	}
	for _, c := range r.conns {
		_ = c.Close()
	}
	r.listener, r.conns = nil, nil
}

// internal reads a page of lark's internal listener.
func (e *env) internal(path string) (int, string) {
	e.t.Helper()
	r, err := http.NewRequestWithContext(e.t.Context(), http.MethodGet, "http://"+e.addrs["internal"].String()+path, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	return resp.StatusCode, string(b)
}

// within is eventually with a longer time, for what waits for a backoff.
func within(t *testing.T, what string, check func() bool) {
	t.Helper()
	for deadline := time.Now().Add(40 * time.Second); !check(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited in vain for %s", what)
		}
	}
}

// connected waits for the gauge of the NATS connection to be value, with
// lark ready all the while.
func (e *env) connected(t *testing.T, value string) {
	t.Helper()
	within(t, "messaging_client_connected "+value, func() bool {
		if code, body := e.internal("/readyz"); code != http.StatusOK {
			t.Fatalf("not ready: %d %s", code, body)
		}
		_, metrics := e.internal("/metrics")
		return slices.ContainsFunc(strings.Split(metrics, "\n"), func(line string) bool {
			return strings.HasPrefix(line, "messaging_client_connected{") && strings.HasSuffix(line, " "+value)
		})
	})
}

// lark starts without NATS, and serves on when it goes: users read and send
// over HTTP, limited as ever, and what goes to devices, push services and
// other backends, and comes from ward, waits.
func TestNATSOutages(t *testing.T) {
	t.Parallel()
	way := newRelay(t)
	e := start(t, settings{way: way, sendRate: 3, deliveryInterval: "200ms", extra: "\n[events]\nenabled = true\ninterval = \"200ms\"\n"})
	e.connected(t, "0")
	within(t, "the missing connection in the log", func() bool { return strings.Contains(e.log.String(), "not connected to NATS yet") })

	team := e.group("ada", "bob", "carl").GetConversationId()
	path := fmt.Sprintf("/v1/conversations/%d", team)
	device := e.connect("carl", "c1")
	e.ward.setTargets("bob", target("phone", "fcm", "tok", ""))
	post := func(user, id string) int {
		t.Helper()
		began := time.Now()
		status, _ := e.api(user, http.MethodPost, path+"/messages", &chatv1.SendMessageRequest{ClientMsgId: id, Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: id}, nil)
		if took := time.Since(began); took > 3*time.Second {
			t.Errorf("sending %s took %s", id, took)
		}
		return status
	}
	if status := post("ada", "m1"); status != http.StatusOK {
		t.Fatalf("sending without NATS: %d", status)
	}
	if status, problem := e.api("ada", http.MethodPost, path+":typing", &chatv1.TypingRequest{Typing: true}, nil); status != http.StatusOK {
		t.Errorf("typing without NATS: %d %v", status, problem)
	}
	var page chatv1.PullMessagesResponse
	if status, problem := e.api("bob", http.MethodGet, path+"/messages", nil, &page); status != http.StatusOK || !slices.ContainsFunc(page.GetMessages(), func(m *chatv1.Message) bool { return m.GetText() == "m1" }) {
		t.Fatalf("reading without NATS: %d %v %v", status, problem, &page)
	}
	// Each replica limits on its own meanwhile.
	limited := false
	for i := range 10 {
		limited = limited || post("carl", fmt.Sprint("c", i)) == http.StatusTooManyRequests
	}
	if !limited {
		t.Error("nothing limits sends without NATS")
	}
	e.event("user.deleted", map[string]any{"user": map[string]any{"userId": "dora"}})
	e.push.none(t, 500*time.Millisecond)

	// NATS comes for the first time.
	way.open(t)
	e.connected(t, "1")
	within(t, "ward's events consumed", e.hearsWard)
	got := func(text string) {
		t.Helper()
		within(t, "the frame of "+text, func() bool {
			for len(device.frames) > 0 {
				var p chatv1.MessagePush
				if f := <-device.frames; f.Kind == pushKind && f.Command == uint32(chatv1.Command_COMMAND_MESSAGE_PUSH) && proto.Unmarshal(f.Payload, &p) == nil && p.GetMessage().GetText() == text {
					return true
				}
			}
			return false
		})
	}
	got("m1")
	if s := e.push.next(t); s.Token != "tok" {
		t.Errorf("pushed to %s", s.Token)
	}
	b := e.backend("outage")
	told := func(text string) {
		t.Helper()
		within(t, "the event of "+text, func() bool {
			b.mu.Lock()
			defer b.mu.Unlock()
			return slices.ContainsFunc(b.heard, func(h heard) bool {
				return h.t == event.MessageCreated && h.message.Content != nil && h.message.Content.Text == text
			})
		})
	}
	told("m1")
	// The limits are shared from now on, and pier's requests answered.
	time.Sleep(1500 * time.Millisecond) // resil skips a store that failed for a second
	e.send("ada", "a1", team, "m2", "m2")
	within(t, "the counters", func() bool {
		_, err := e.js.Stream(t.Context(), "lark_limits")
		return err == nil
	})

	// It goes, and comes back.
	way.cut()
	e.connected(t, "0")
	within(t, "the lost connection in the log", func() bool { return strings.Contains(e.log.String(), "disconnected from NATS") })
	if status := post("bob", "m3"); status != http.StatusOK {
		t.Fatalf("sending after NATS went: %d", status)
	}
	way.open(t)
	e.connected(t, "1")
	got("m3")
	told("m3")
	e.send("bob", "b1", team, "m4", "m4")

	told("m4")

	// lark also stops in good time without NATS, with messages that wait,
	// which start sees to.
	way.cut()
	e.connected(t, "0")
	if status := post("bob", "m5"); status != http.StatusOK {
		t.Fatalf("sending after NATS went again: %d", status)
	}
}
