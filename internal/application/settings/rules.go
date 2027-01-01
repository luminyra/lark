package settings

import (
	"fmt"
	"slices"
	"time"

	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
)

const (
	// maxReactions bounds the bounds of reactions, which come with each
	// message.
	maxReactions   = 1000
	maxReportKinds = 30
	// maxTime bounds the windows and the retention.
	maxTime = 10 * 365 * 24 * time.Hour
	// maxRate bounds the bounds of what a user does in groups.
	maxRate = 1_000_000
	// maxWindow bounds the windows of rates: the counters are kept for no
	// longer.
	maxWindow = chats.QuotaWindow
	// maxDailyBytes bounds the bytes that a user uploads a day, 1 TiB.
	maxDailyBytes = 1 << 40
	// maxMentions bounds the users that a message mentions, whose IDs come
	// with it everywhere.
	maxMentions = 500
)

// DefaultGroupRates are those of an app that has none, such as one from before
// there were any.
var DefaultGroupRates = chats.GroupRates{Created: 10, Added: 200}

// DefaultRules returns the rules of an app that was just added.
func DefaultRules() chats.Rules {
	return chats.Rules{
		DirectReceipts: true, Groups: chat.GroupRules{MaxMembers: 1000, MembersCanAdd: true},
		GroupRates:   DefaultGroupRates,
		RecallWindow: 2 * time.Minute, EditWindow: 24 * time.Hour, ModeratorsRecall: true,
		Reactions: chats.ReactionRules{ReactionLimits: chat.ReactionLimits{MaxPerUser: 10, MaxEmojis: 50}},
		Reports: chats.ReportRules{
			Kinds: []string{"spam", "harassment", "hate", "violence", "sexual", "illegal", "other"}, CopyRetention: 90 * 24 * time.Hour,
		},
	}
}

// Check reports the first thing wrong with the rules of an app.
func Check(r chats.Rules) error {
	if r.DirectAccess != chat.AccessOpen && r.DirectAccess != chat.AccessRestricted {
		return invalid("direct_access", "must be open or restricted")
	}
	if r.Groups.MaxMembers < 2 || r.Groups.MaxMembers > chat.MaxMembers {
		return invalid("max_group_members", fmt.Sprintf("must be 2 to %d", chat.MaxMembers))
	}
	for field, n := range map[string]int{"group_rates.created": r.GroupRates.Created, "group_rates.added": r.GroupRates.Added} {
		if n < 0 || n > maxRate {
			return invalid(field, fmt.Sprintf("must be up to %d, or zero for no limit", maxRate))
		}
	}
	if err := checkLimits(r.Limits); err != nil {
		return err
	}
	for field, window := range map[string]time.Duration{"recall_window_seconds": r.RecallWindow, "edit_window_seconds": r.EditWindow} {
		if window < 0 || window > maxTime || window%time.Second != 0 {
			return invalid(field, "must be whole seconds, up to 10 years, or zero for always")
		}
	}
	for field, most := range map[string]int{"reactions.max_per_user": r.Reactions.MaxPerUser, "reactions.max_emojis": r.Reactions.MaxEmojis} {
		// Those of reactions that are off are kept for when they are turned on.
		if most < 0 || most > maxReactions || most == 0 && r.Reactions.Enabled {
			return invalid(field, fmt.Sprintf("must be 1 to %d", maxReactions))
		}
	}
	x := r.Reports
	if x.Enabled && len(x.Kinds) == 0 {
		return invalid("report_kinds", "must list the kinds of report that users choose from")
	}
	if len(x.Kinds) > maxReportKinds {
		return invalid("report_kinds", fmt.Sprintf("must be at most %d", maxReportKinds))
	}
	for i, k := range x.Kinds {
		if !chat.ValidReportKind(k) || slices.Index(x.Kinds, k) != i {
			return invalid("report_kinds", "must each be a name of its own, of lower case letters, digits, _ and -")
		}
	}
	// Also with reports off: those from before still have their copies.
	if x.CopyRetention < time.Second || x.CopyRetention > maxTime || x.CopyRetention%time.Second != 0 {
		return invalid("report_copy_retention_seconds", "must be whole seconds, 1 or more, up to 10 years")
	}
	return nil
}

// checkLimits reports the first thing wrong with the limits that an app sets.
func checkLimits(l chats.LimitRules) error {
	for field, r := range map[string]*chats.Rate{"send_rate": l.Send, "typing_rate": l.Typing, "search_rate": l.Search, "report_rate": l.Report} {
		if r == nil {
			continue
		}
		if r.Max < 0 || r.Max > maxRate {
			return invalid("limits."+field+".max", fmt.Sprintf("must be up to %d, or zero for no limit", maxRate))
		}
		if r.Window < 0 || r.Window > maxWindow || r.Window%time.Second != 0 || r.Window == 0 && r.Max > 0 {
			return invalid("limits."+field+".window_seconds", fmt.Sprintf("must be 1 to %d", maxWindow/time.Second))
		}
	}
	if n := l.DailyUploads; n != nil && (*n < 0 || *n > maxRate) {
		return invalid("limits.daily_uploads", fmt.Sprintf("must be up to %d, or zero for no limit", maxRate))
	}
	if n := l.DailyBytes; n != nil && (*n < 0 || *n > maxDailyBytes) {
		return invalid("limits.daily_upload_bytes", "must be up to 1 TiB, or zero for no limit")
	}
	if n := l.MaxMentions; n != nil && (*n < 1 || *n > maxMentions) {
		return invalid("limits.max_mentions", fmt.Sprintf("must be 1 to %d", maxMentions))
	}
	return nil
}

// same reports whether two settings that may be left out are the same.
func same[T comparable](a, b *T) bool { return a == b || a != nil && b != nil && *a == *b }

// differing returns the names of the settings in which r is not as old, as the
// operators' API names them.
func differing(r, old chats.Rules) []string {
	var out []string
	note := func(name string, same bool) {
		if !same {
			out = append(out, name)
		}
	}
	note("restricted_direct_access", r.DirectAccess == old.DirectAccess)
	note("direct_read_receipts", r.DirectReceipts == old.DirectReceipts)
	note("group_read_receipts", r.GroupReceipts == old.GroupReceipts)
	note("group_additions", r.AdminAdditions == old.AdminAdditions && r.Groups.MembersCanAdd == old.Groups.MembersCanAdd)
	note("members_can_mention_all", r.Groups.MembersCanMentionAll == old.Groups.MembersCanMentionAll)
	note("max_group_members", r.Groups.MaxMembers == old.Groups.MaxMembers)
	note("group_rates", r.GroupRates == old.GroupRates)
	note("send_rate", same(r.Limits.Send, old.Limits.Send))
	note("typing_rate", same(r.Limits.Typing, old.Limits.Typing))
	note("search_rate", same(r.Limits.Search, old.Limits.Search))
	note("report_rate", same(r.Limits.Report, old.Limits.Report))
	note("daily_uploads", same(r.Limits.DailyUploads, old.Limits.DailyUploads))
	note("daily_upload_bytes", same(r.Limits.DailyBytes, old.Limits.DailyBytes))
	note("max_mentions", same(r.Limits.MaxMentions, old.Limits.MaxMentions))
	note("strict_mentions", r.StrictMentions == old.StrictMentions)
	note("recall_window_seconds", r.RecallWindow == old.RecallWindow)
	note("edit_window_seconds", r.EditWindow == old.EditWindow)
	note("moderators_recall", r.ModeratorsRecall == old.ModeratorsRecall)
	note("reactions", r.Reactions == old.Reactions)
	note("reports_enabled", r.Reports.Enabled == old.Reports.Enabled)
	note("report_kinds", slices.Equal(r.Reports.Kinds, old.Reports.Kinds))
	note("report_copy_retention_seconds", r.Reports.CopyRetention == old.Reports.CopyRetention)
	note("hide_previews", r.HidePreviews == old.HidePreviews)
	return out
}
