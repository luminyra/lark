package chat

import "github.com/luminyra/errs"

// The errors of the domain. Each has a stable code, which clients see as
// the code of a failed pier response and as the reason of an HTTP error,
// and a message meant for end users.
var (
	ErrNotFound        = sentinel("LARK_CONVERSATION_NOT_FOUND", "No such conversation.")
	ErrNotMember       = sentinel("LARK_NOT_MEMBER", "You are not a member of this conversation.")
	ErrForbidden       = sentinel("LARK_FORBIDDEN", "You may not do that in this conversation.")
	ErrNotGroup        = sentinel("LARK_NOT_A_GROUP", "Only groups can do that.")
	ErrMessageNotFound = sentinel("LARK_MESSAGE_NOT_FOUND", "No such message.")
	ErrNotRecallable   = sentinel("LARK_NOT_RECALLABLE", "This message cannot be recalled.")
	ErrRecallExpired   = sentinel("LARK_RECALL_EXPIRED", "It is too late to recall this message.")
	ErrNotEditable     = sentinel("LARK_NOT_EDITABLE", "This message cannot be edited.")
	ErrEditExpired     = sentinel("LARK_EDIT_EXPIRED", "It is too late to edit this message.")
	ErrGroupFull       = sentinel("LARK_GROUP_FULL", "The group has as many members as it may.")
	ErrRejected        = sentinel("LARK_CONTENT_REJECTED", "The message contains words that are not allowed.")
	ErrRateLimited     = sentinel("LARK_RATE_LIMITED", "You are sending too fast. Try again in a moment.")
	ErrTooLarge        = sentinel("LARK_TOO_LARGE", "The message is too large.")
	ErrInvalid         = sentinel("LARK_INVALID_ARGUMENT", "The request is invalid.")
	ErrInvalidCursor   = sentinel("LARK_INVALID_CURSOR", "The sync cursor is invalid.")
	ErrCursorExpired   = sentinel("LARK_CURSOR_EXPIRED", "The sync cursor is too old. Reload the conversations.")
	ErrUploadsOff      = sentinel("LARK_UPLOADS_UNAVAILABLE", "Uploads are not available.")
	ErrUploadRefused   = sentinel("LARK_UPLOAD_REFUSED", "This file cannot be uploaded.")
	ErrUploadQuota     = sentinel("LARK_UPLOAD_LIMIT", "You have uploaded too much today. Try again tomorrow.")
	// ErrContactDenied refuses a direct conversation or a message in one
	// without saying why: the app's backend decides who may talk.
	ErrContactDenied  = sentinel("LARK_CONTACT_DENIED", "You cannot message this user.")
	ErrAccessConflict = sentinel("LARK_ACCESS_CONFLICT", "Another decision has this revision.")
	ErrMemberSilenced = sentinel("LARK_MEMBER_SILENCED", "You cannot speak in this group for now.")
	// ErrSearchOff says that the operator did not turn searching on.
	ErrSearchOff = sentinel("LARK_SEARCH_UNAVAILABLE", "Search is not available.")
	// ErrSearchTooBroad says that a search did not end within its time.
	ErrSearchTooBroad = sentinel("LARK_SEARCH_TOO_BROAD", "The search took too long. Add words, or narrow it to a conversation or a time.")
	// ErrReactionsOff says that the operator did not turn reactions on.
	ErrReactionsOff     = sentinel("LARK_REACTIONS_UNAVAILABLE", "Reactions are not available.")
	ErrNotReactable     = sentinel("LARK_NOT_REACTABLE", "You cannot react to this message.")
	ErrTooManyReactions = sentinel("LARK_TOO_MANY_REACTIONS", "The message has as many reactions as it may.")
	ErrGroupSilenced    = sentinel("LARK_GROUP_SILENCED", "Only the owner and admins can speak in this group for now.")
	// ErrGroupDisbanded answers a retry of creating a group that is gone.
	ErrGroupDisbanded = sentinel("LARK_GROUP_DISBANDED", "The group was disbanded.")
	// ErrReportsOff says that the operator did not turn reports on in the
	// app.
	ErrReportsOff    = sentinel("LARK_REPORTS_UNAVAILABLE", "Reporting messages is not available.")
	ErrNotReportable = sentinel("LARK_NOT_REPORTABLE", "You cannot report this message.")
	// The errors of the operators' calls alone.
	ErrReportNotFound = sentinel("LARK_REPORT_NOT_FOUND", "No such report.")
	ErrReportSettled  = sentinel("LARK_REPORT_SETTLED", "The report was settled already.")
	ErrReportExpired  = sentinel("LARK_REPORT_EXPIRED", "The copies of the messages were deleted.")
	ErrMemberNotFound = sentinel("LARK_MEMBER_NOT_FOUND", "No such member.")
	ErrLastMember     = sentinel("LARK_LAST_MEMBER", "This is the last member. Disband the group instead.")
	ErrAppNotFound    = sentinel("LARK_APP_NOT_FOUND", "lark serves no such app.")
	// The errors of the settings of apps.
	ErrKeyNotFound  = sentinel("LARK_KEY_NOT_FOUND", "The app has no such key.")
	ErrPushNotFound = sentinel("LARK_PUSH_NOT_FOUND", "Push is not set up for the app.")
	ErrAppExists    = sentinel("LARK_APP_EXISTS", "lark serves the app already.")
	ErrAppInUse     = sentinel("LARK_APP_IN_USE", "The app has conversations, reports or records of its users here. Turn it off instead.")
	// ErrAppGone refuses to begin something in an app that was deleted.
	ErrAppGone = sentinel("LARK_UNKNOWN_APP", "lark does not serve the app.")
	// ErrAppUnusable refuses what is of an app whose settings cannot be read,
	// for the caller to try again.
	ErrAppUnusable = sentinel("LARK_APP_UNUSABLE", "The settings of the app cannot be read, so lark cannot serve it now. Try again later.")
	// ErrSettingsChanged refuses a change of settings that somebody else
	// changed since they were read.
	ErrSettingsChanged = sentinel("LARK_SETTINGS_CHANGED", "The settings were changed meanwhile. Read them again.")
	// ErrWardUnavailable marks a check that needs ward's answer.
	ErrWardUnavailable = sentinel("LARK_WARD_UNAVAILABLE", "ward did not answer, so this could not be checked. Try again.")
)

// Field names the request field an error is about.
const Field errs.Key[string] = "field"

func sentinel(code, public string) error {
	return errs.Sentinel(code, errs.Code.Attr(code), errs.Public.Attr(public))
}

// Invalid returns an error matching ErrInvalid about field, with message
// for end users.
func Invalid(field, message string) error {
	return errs.Wrap(ErrInvalid, message, errs.Public.Attr(message), Field.Attr(field))
}

// InternalAddress refuses a setting whose address lark does not call. It
// matches ErrInvalid, with a code of its own.
func InternalAddress(field string) error {
	message := field + ": is an address in an internal network, which lark does not call unless push.allow_networks in its configuration lists it"
	return errs.Wrap(ErrInvalid, message, errs.Code.Attr("LARK_INTERNAL_ADDRESS"), errs.Public.Attr(message), Field.Attr(field))
}

func tooManyReactions(message string) error {
	return errs.Wrap(ErrTooManyReactions, message, errs.Public.Attr(message))
}

// TooLarge returns an error matching ErrTooLarge about field.
func TooLarge(field string) error {
	return errs.Wrap(ErrTooLarge, field+" is too large", Field.Attr(field))
}
