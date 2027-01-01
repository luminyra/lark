package chat

import "regexp"

// NotificationLevel is which messages a user gets push notifications of.
type NotificationLevel int8

const (
	NotifyAll NotificationLevel = 1
	// NotifyMentions is direct conversations, groups where the user is the only
	// person among machines, and what mentions the user.
	NotifyMentions NotificationLevel = 2
	NotifyNone     NotificationLevel = 3
)

// NotificationPreview is what a push notification shows of a message.
type NotificationPreview int8

const (
	PreviewFull NotificationPreview = 1
	// PreviewSender shows who wrote, and where, but not what.
	PreviewSender NotificationPreview = 2
	// PreviewHidden shows only that there is a message.
	PreviewHidden NotificationPreview = 3
)

// NotificationSettings are a user's own settings of push notifications. The
// zero value is that of a user who never set any, and acts as the defaults.
type NotificationSettings struct {
	Level   NotificationLevel
	Preview NotificationPreview
	// Silent notifications make no sound.
	Silent bool
	// MuteMachines leaves out what machines send, unless it mentions the user.
	MuteMachines bool
	// Language is a BCP 47 tag, or empty for the wording of the configuration.
	Language string
}

// WithDefaults names the defaults of a level and preview that are not set.
func (s NotificationSettings) WithDefaults() NotificationSettings {
	if s.Level == 0 {
		s.Level = NotifyAll
	}
	if s.Preview == 0 {
		s.Preview = PreviewFull
	}
	return s
}

// languageTag is the form of a BCP 47 tag, without a look at its registry.
var languageTag = regexp.MustCompile(`^[A-Za-z]{2,8}(-[A-Za-z0-9]{1,8})*$`)

const maxLanguageBytes = 64

// Validate refuses what is not known, with the defaults set.
func (s NotificationSettings) Validate() error {
	switch {
	case s.Level < NotifyAll || s.Level > NotifyNone:
		return Invalid("settings.level", "settings.level is not one that lark knows")
	case s.Preview < PreviewFull || s.Preview > PreviewHidden:
		return Invalid("settings.preview", "settings.preview is not one that lark knows")
	case s.Language != "" && (len(s.Language) > maxLanguageBytes || !languageTag.MatchString(s.Language)):
		return Invalid("settings.language", "settings.language must be a BCP 47 tag, such as zh-Hans")
	}
	return nil
}

// Wants reports whether the user is to be notified of a message: whether it can
// only be meant for them, mentions them and is a machine's. Muting a
// conversation comes on top.
func (s NotificationSettings) Wants(direct, mentioned, machine bool) bool {
	switch {
	case s.Level == NotifyNone:
		return false
	case mentioned:
		return true
	case machine && s.MuteMachines:
		return false
	}
	return direct || s.Level != NotifyMentions
}
