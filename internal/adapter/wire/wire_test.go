package wire

import (
	"math"
	"testing"
)

func TestCount32(t *testing.T) {
	for n, want := range map[int]int32{-1: 0, 0: 0, 7: 7, math.MaxInt32: math.MaxInt32, math.MaxInt32 + 1: math.MaxInt32} {
		if got := count32(n); got != want {
			t.Fatalf("count32(%d) = %d, want %d", n, got, want)
		}
	}
}
