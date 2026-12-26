package api

import (
	"errors"
	"strings"
	"testing"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"google.golang.org/protobuf/proto"
)

func TestFitting(t *testing.T) {
	m := func(n int) *chatv1.Message { return &chatv1.Message{Text: strings.Repeat("x", n)} }
	for i, tc := range []struct {
		items []*chatv1.Message
		want  int
	}{
		{nil, 0}, {[]*chatv1.Message{m(10)}, 1}, {[]*chatv1.Message{m(5000)}, 1}, {[]*chatv1.Message{m(400), m(400), m(400)}, 2}, {[]*chatv1.Message{m(5000), m(1)}, 1},
	} {
		got := fitting(tc.items, 1000)
		if got != tc.want {
			t.Errorf("%d: %d", i, got)
		}
		if n := proto.Size(&chatv1.PullMessagesResponse{Messages: tc.items[:got]}); got > 1 && n > 1000 {
			t.Errorf("%d: %d bytes", i, n)
		}
	}
}

func TestPage(t *testing.T) {
	var asked []int
	run := func(sizes []int, size int32) (int, error) {
		asked = nil
		return page(size, func(n int) (int, error) {
			asked = append(asked, n)
			if n == 0 || n > len(sizes) {
				n = len(sizes)
			}
			if n == 13 {
				return 0, errors.New("no")
			}
			return n, nil
		}, func(n int) (int, int) {
			fits, sum := 0, 0
			for _, s := range sizes[:n] {
				if sum += s; sum > 10 && fits > 0 {
					break
				}
				fits++
			}
			return fits, n
		})
	}
	if n, err := run([]int{1, 1, 1}, 0); n != 3 || err != nil || len(asked) != 1 {
		t.Error(n, err, asked)
	}
	if n, err := run([]int{6, 6, 6}, 100); n != 1 || err != nil || len(asked) != 2 || asked[1] != 1 {
		t.Error(n, err, asked)
	}
	if n, err := run([]int{50}, 7); n != 1 || err != nil || len(asked) != 1 {
		t.Error(n, err, asked)
	}
	if _, err := run(make([]int, 13), 0); err == nil {
		t.Error("the error is lost")
	}
}
