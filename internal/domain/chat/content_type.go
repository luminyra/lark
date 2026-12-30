package chat

import (
	"regexp"
	"strings"
)

var contentType = regexp.MustCompile(`^[a-z0-9][a-z0-9!#$&^_.+-]{0,62}/[a-z0-9][a-z0-9!#$&^_.+-]{0,62}$`)

// ContentType returns the canonical form of a media type that attachments may
// have. It refuses types with parameters, and those of files that can run
// script in a browser, whatever the configuration.
func ContentType(t string) (string, bool) {
	t = strings.ToLower(strings.TrimSpace(t))
	return t, contentType.MatchString(t) && !scriptable(t)
}

// scriptable reports whether a browser that opens a file of the content type t
// may run script in it, or in a part of it, as crate has it.
func scriptable(t string) bool {
	top, sub, _ := strings.Cut(t, "/")
	switch {
	case top == "multipart" || top == "message":
		return true
	case sub == "xml" || strings.HasSuffix(sub, "+xml") || strings.HasPrefix(sub, "xml-") || strings.HasPrefix(sub, "svg"):
		return true
	case strings.Contains(sub, "html") || strings.Contains(sub, "javascript") || strings.Contains(sub, "ecmascript"):
		return true
	case top == "text" && (sub == "jscript" || sub == "livescript" || sub == "xsl"):
		return true
	}
	return false
}

// Shown returns the canonical form of t if a browser may show files of it,
// which are images, sounds and videos. It saves all others. A download is
// answered with this type, so that it does not matter what the file really is,
// or what its sender says.
func Shown(t string) (string, bool) {
	t, ok := ContentType(t)
	top, _, _ := strings.Cut(t, "/")
	return t, ok && (top == "image" || top == "audio" || top == "video")
}
