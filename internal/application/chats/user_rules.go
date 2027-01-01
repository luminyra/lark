package chats

// UserRules are the rules and limits that an app's users act under.
type UserRules struct {
	Rules
	MaxTextBytes, MaxMentions int
	// Uploads is nil when uploads are off.
	Uploads UploadRules
}

// UserRules returns the rules and limits that hold for the caller now. It is
// the one place that says where each comes from: the app, or the configuration
// for all apps.
func (s *Service) UserRules(caller Caller) UserRules {
	rules := s.app(caller.App).Rules
	r := UserRules{
		Rules: rules, MaxTextBytes: s.o.Limits.MaxTextBytes, MaxMentions: rules.Limits.over(s.o.Defaults).MaxMentions,
	}
	if s.o.Storage != nil {
		r.Uploads = s.o.Uploads
	}
	return r
}
