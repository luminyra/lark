package settings

import (
	"fmt"
	"slices"
	"time"

	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
)

const (
	// maxMembers bounds the largest group that an app may allow, every member
	// of which hears of each message.
	maxMembers = 100_000
	// maxReactions bounds the bounds of reactions, which come with each
	// message.
	maxReactions   = 1000
	maxReportKinds = 30
	// maxTime bounds the windows and the retention.
	maxTime = 10 * 365 * 24 * time.Hour
	// maxRate bounds the bounds of what a user does in groups.
	maxRate = 1_000_000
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
	if r.Groups.MaxMembers < 2 || r.Groups.MaxMembers > maxMembers {
		return invalid("max_group_members", fmt.Sprintf("must be 2 to %d", maxMembers))
	}
	for field, n := range map[string]int{"group_rates.created": r.GroupRates.Created, "group_rates.added": r.GroupRates.Added} {
		if n < 0 || n > maxRate {
			return invalid(field, fmt.Sprintf("must be up to %d, or zero for no limit", maxRate))
		}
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
