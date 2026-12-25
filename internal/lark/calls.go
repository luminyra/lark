package lark

import (
	"context"
	"io"
	"sync"
	"time"

	"github.com/luminyra/dove"
)

// callsRetry is how often lateCalls looks whether NATS is there.
const callsRetry = 200 * time.Millisecond

// lateCalls is a dove.CallReceiver that needs no connection to NATS to start
// or to stop. It subscribes once there is one, since the server has to
// confirm the subscription, which the client then renews by itself; and it
// does not wait for the server to end it when the connection is gone.
type lateCalls struct {
	conn   interface{ IsConnected() bool }
	answer func() (dove.CallReceiver, error)
	info   dove.SourceInfo

	stopped chan struct{} // closed by Drain and Close
	mu      sync.Mutex
	calls   dove.CallReceiver
}

// newCalls subscribes at once when conn is up, and with the first Receive
// after it is otherwise.
func newCalls(conn interface{ IsConnected() bool }, info dove.SourceInfo, answer func() (dove.CallReceiver, error)) (*lateCalls, error) {
	l := &lateCalls{conn: conn, answer: answer, info: info, stopped: make(chan struct{})}
	_, err := l.subscribed()
	return l, err
}

// subscribed returns the subscription, made if there is a connection, or nil
// without one.
func (l *lateCalls) subscribed() (dove.CallReceiver, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.calls != nil {
		return l.calls, nil
	}
	select {
	case <-l.stopped:
		return nil, io.ErrClosedPipe
	default:
	}
	if !l.conn.IsConnected() {
		return nil, nil
	}
	calls, err := l.answer()
	if err != nil {
		return nil, err
	}
	l.calls = calls
	return calls, nil
}

func (l *lateCalls) Receive(ctx context.Context) (dove.Call, error) {
	for {
		calls, err := l.subscribed()
		if err != nil {
			return nil, err
		}
		if calls != nil {
			return calls.Receive(ctx)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-l.stopped:
		case <-time.After(callsRetry):
		}
	}
}

// stop ends the wait for a connection and returns the subscription, nil if
// there was none.
func (l *lateCalls) stop() dove.CallReceiver {
	l.mu.Lock()
	defer l.mu.Unlock()
	select {
	case <-l.stopped:
	default:
		close(l.stopped)
	}
	return l.calls
}

func (l *lateCalls) Describe() dove.SourceInfo { return l.info }

func (l *lateCalls) As(target any) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.calls != nil && l.calls.As(target)
}

// Drain ends the subscription, and without a connection drops the requests
// that wait: nothing could answer them.
func (l *lateCalls) Drain() error {
	calls := l.stop()
	switch {
	case calls == nil:
		return nil
	case !l.conn.IsConnected():
		return calls.Close()
	}
	return calls.Drain()
}

func (l *lateCalls) Close() error {
	if calls := l.stop(); calls != nil {
		return calls.Close()
	}
	return nil
}
