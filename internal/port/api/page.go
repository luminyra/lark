package api

import "google.golang.org/protobuf/proto"

// DefaultPageBytes is what the lists of an answer may take without
// API.PageBytes: a WebSocket connection of pier carries 64 KiB, of which some
// is left for the rest of the answer.
const DefaultPageBytes = 60_000

// fitting returns how many items from the start take no more than budget bytes
// as the elements of a list: at least one, so that every page goes on.
func fitting[T proto.Message](items []T, budget int) int {
	for i, m := range items {
		n := proto.Size(m)
		// The tag of the field and the length, of up to three bytes.
		if budget -= n + 4; budget < 0 {
			return max(i, 1)
		}
	}
	return len(items)
}

// page answers with ask, and asks again for fewer while the items that it
// returns do not fit: where a page ends and what the next one starts with is
// then as if the caller had asked for so many. Each time it is fewer, down to
// one.
func page[R any](size int32, ask func(size int) (R, error), fit func(R) (fitting, of int)) (R, error) {
	for n := int(size); ; {
		answer, err := ask(n)
		if err != nil {
			return answer, err
		}
		fits, of := fit(answer)
		if fits >= of {
			return answer, nil
		}
		n = fits
	}
}

func (a *API) pageBytes() int {
	if a.PageBytes > 0 {
		return a.PageBytes
	}
	return DefaultPageBytes
}
