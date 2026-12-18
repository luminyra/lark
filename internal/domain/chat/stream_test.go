package chat

import (
	"errors"
	"testing"
	"time"
)

func TestStreamAppend(t *testing.T) {
	limits := Limits{MaxTextBytes: 8}
	var s Stream
	for i, c := range []struct {
		index     int
		piece     string
		duplicate bool
		err       error
	}{
		{0, "Hel", false, nil},
		{0, "Hel", true, nil}, // a retry
		{2, "!", false, ErrStreamOutOfOrder},
		{-1, "x", false, ErrInvalid},
		{1, "", false, ErrInvalid},
		{1, "\xff", false, ErrInvalid},
		{1, "lo, world", false, ErrTooLarge},
		{1, "lo", false, nil},
	} {
		duplicate, err := s.Append(c.index, c.piece, limits)
		if duplicate != c.duplicate || !errors.Is(err, c.err) || (c.err == nil) != (err == nil) {
			t.Errorf("%d: %v, %v", i, duplicate, err)
		}
	}
	if s.Text != "Hello" || s.NextIndex != 2 {
		t.Errorf("stream %+v", s)
	}
}

func TestStreamLive(t *testing.T) {
	now := time.Now()
	s := Stream{State: StreamActive, ExpiresAt: now.Add(time.Second)}
	if !s.Live(now) || s.Live(now.Add(time.Second)) {
		t.Error("expiry")
	}
	s.State = StreamFinished
	if s.Live(now) {
		t.Error("an ended stream is live")
	}
}

func TestGrown(t *testing.T) {
	if piece, replace := Grown("Hel", "Hello"); piece != "lo" || replace {
		t.Errorf("grown %q %v", piece, replace)
	}
	if piece, replace := Grown("a d", "a ****"); piece != "a ****" || !replace {
		t.Errorf("rewritten %q %v", piece, replace)
	}
}

func TestCheckClientMsgID(t *testing.T) {
	for _, id := range []string{"", "a b", string(make([]byte, MaxClientMsgID+1))} {
		if CheckClientMsgID(id) == nil {
			t.Errorf("accepted %q", id)
		}
	}
	if err := CheckClientMsgID("m-1"); err != nil {
		t.Error(err)
	}
}

func TestMachines(t *testing.T) {
	m := Machines{MachinePrefix, "agent:"}
	for id, want := range map[string]bool{"machine_1": true, "agent:helper": true, "alice": false, "agentx": false} {
		if m.Is(id) != want {
			t.Errorf("%s: %v", id, !want)
		}
	}
	if (Machines{}).Is("machine_1") {
		t.Error("no prefixes match")
	}
}
