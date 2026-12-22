package api

import (
	"testing"

	"github.com/luminyra/lark/internal/domain/chat"
)

func TestKindName(t *testing.T) {
	for k, want := range map[chat.Kind]string{chat.Text: "text", chat.Image: "image", chat.File: "file", chat.Audio: "audio", chat.Video: "video", chat.Custom: "custom", chat.Edit: "other"} {
		if got := kindName(k); got != want {
			t.Errorf("kindName(%d) = %q", k, got)
		}
	}
}
