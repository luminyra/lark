package chat

import (
	"errors"
	"slices"
	"testing"

	"github.com/luminyra/errs"
)

func TestReactionLimits(t *testing.T) {
	l := ReactionLimits{MaxPerUser: 2, MaxEmojis: 3}
	on := []ReactionCount{{Emoji: "a", Count: 1, Mine: true}, {Emoji: "b", Count: 2}}
	if err := l.Check(on, "c"); err != nil {
		t.Errorf("within: %v", err)
	}
	full := append(slices.Clone(on), ReactionCount{Emoji: "c", Count: 1})
	if err := l.Check(full, "b"); err != nil {
		t.Errorf("an emoji that is there: %v", err)
	}
	err := l.Check(full, "d")
	if message, _ := errs.Public.Outer(err); !errors.Is(err, ErrTooManyReactions) || message != "A message can have at most 3 different reactions." {
		t.Errorf("too many emoji: %v, %q", err, message)
	}
	full[1].Mine = true
	if err := l.Check(full, "c"); !errors.Is(err, ErrTooManyReactions) {
		t.Errorf("too many of one's own: %v", err)
	}
}

func TestCanReact(t *testing.T) {
	for _, m := range []Message{{Kind: System}, {Kind: React}, {Kind: Edit}, {Kind: Text, Recalled: true}} {
		if err := m.CanReact(); !errors.Is(err, ErrNotReactable) {
			t.Errorf("%+v: %v", m, err)
		}
	}
	if err := (Message{Kind: File}).CanReact(); err != nil {
		t.Errorf("a file: %v", err)
	}
	reaction := Message{Kind: React, TargetSeq: 4, Content: Content{Reaction: &ReactionChange{Emoji: "a"}}}
	if got := reaction.SeenFrom(5); got.Content.Reaction != nil || got.TargetSeq != 4 {
		t.Errorf("from after its message: %+v", got)
	}
	if got := reaction.SeenFrom(4); got.Content.Reaction == nil {
		t.Errorf("from its message: %+v", got)
	}
	if err := (Draft{ClientMsgID: "1", Kind: Text, Content: Content{Text: "x", Reaction: &ReactionChange{}}}).Validate(Limits{MaxTextBytes: 9}, ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("a draft with a reaction: %v", err)
	}
}
