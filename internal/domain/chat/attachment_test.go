package chat

import "testing"

func TestUnsafeAttachments(t *testing.T) {
	for _, key := range []string{"app/../x", "app//x", "app/./x", "/app/x", "app/..", "app/"} {
		for _, a := range []*Attachment{{Key: key}, {Key: "app/file", ThumbnailKey: key}} {
			if err := a.validate(Limits{}, "app/"); err == nil {
				t.Errorf("accepted %+v", a)
			}
		}
	}
}
