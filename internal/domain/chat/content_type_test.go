package chat

import "testing"

func TestContentTypes(t *testing.T) {
	for in, want := range map[string]struct {
		canonical    string
		taken, shown bool
	}{
		"image/png":                      {"image/png", true, true},
		" Audio/WebM ":                   {"audio/webm", true, true},
		"video/mp4":                      {"video/mp4", true, true},
		"application/pdf":                {"application/pdf", true, false},
		"text/plain":                     {"text/plain", true, false},
		"application/vnd.ms-excel":       {"application/vnd.ms-excel", true, false},
		"":                               {},
		"image":                          {},
		"image/*":                        {},
		"image/png, text/html":           {},
		"audio/webm;codecs=opus":         {},
		"application/xml; charset=utf-8": {},
		"text/html":                      {},
		"TEXT/HTML":                      {},
		"image/svg+xml":                  {},
		"application/xhtml+xml":          {},
		"text/xml":                       {},
		"text/javascript":                {},
		"multipart/related":              {},
		"message/rfc822":                 {},
	} {
		got, taken := ContentType(in)
		if taken != want.taken || taken && got != want.canonical {
			t.Errorf("ContentType(%q) = %q, %v", in, got, taken)
		}
		if got, shown := Shown(in); shown != want.shown || shown && got != want.canonical {
			t.Errorf("Shown(%q) = %q, %v", in, got, shown)
		}
	}
}
