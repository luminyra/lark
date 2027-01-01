package delivery

import (
	"cmp"
	"strings"

	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
)

// Texts are the words of notifications that are not a message's own.
type Texts struct {
	// Hidden is the title of a notification that shows nothing of its
	// message, and the name of a sender or group that has none.
	Hidden string `toml:"hidden" env:"HIDDEN" default:"New message"`
	Image  string `toml:"image" env:"IMAGE" default:"[Image]"`
	File   string `toml:"file" env:"FILE" default:"[File]"`
	Audio  string `toml:"audio" env:"AUDIO" default:"[Voice message]"`
	Video  string `toml:"video" env:"VIDEO" default:"[Video]"`
	Custom string `toml:"custom" env:"CUSTOM" default:"[Message]"`
	// Sent stands for the content that a recipient does not want shown.
	Sent string `toml:"sent" env:"SENT" default:"Sent a message"`
	// Mention comes before the content of a message that mentions the
	// recipient.
	Mention string `toml:"mention" env:"MENTION" default:"[Mentioned you]"`
}

// languages are the words of users who set their language.
var languages = map[string]Texts{
	"zh": {
		Hidden: "新消息", Image: "[图片]", File: "[文件]", Audio: "[语音]", Video: "[视频]", Custom: "[消息]",
		Sent: "发来一条消息", Mention: "[有人@我]",
	},
	"en": {
		Hidden: "New message", Image: "[Image]", File: "[File]", Audio: "[Voice]", Video: "[Video]", Custom: "[Message]",
		Sent: "Sent a message", Mention: "[Mentioned you]",
	},
	"ja": {
		Hidden: "新着メッセージ", Image: "[画像]", File: "[ファイル]", Audio: "[音声]", Video: "[動画]", Custom: "[メッセージ]",
		Sent: "メッセージが届きました", Mention: "[あなたへのメンション]",
	},
}

// in returns the words of a language, given as a BCP 47 tag, or t for one
// that lark has none of.
func (t Texts) in(language string) Texts {
	primary, _, _ := strings.Cut(language, "-")
	if words, ok := languages[strings.ToLower(primary)]; ok {
		return words
	}
	return t
}

// content says what e's message is: its text, or for an attachment the word for
// its kind with the name of a file, or the caption of another.
func (t Texts) content(e chats.NotifyEvent) string {
	word, detail := t.of(e.Kind), e.Preview
	switch e.Kind {
	case chat.File:
		detail = cmp.Or(e.FileName, e.Preview)
	case chat.Image, chat.Audio, chat.Video:
	default:
		return cmp.Or(detail, word)
	}
	return strings.TrimSpace(word + " " + detail)
}

func (t Texts) of(kind chat.Kind) string {
	switch kind {
	case chat.Image:
		return t.Image
	case chat.File:
		return t.File
	case chat.Audio:
		return t.Audio
	case chat.Video:
		return t.Video
	case chat.Custom:
		return t.Custom
	}
	return ""
}
