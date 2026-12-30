package chat

import (
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// GroupRules are the operator's limits on groups.
type GroupRules struct {
	// MaxMembers bounds a group's members, the owner included.
	MaxMembers int
	// MembersCanAdd lets every member add others; otherwise only the owner
	// and admins may.
	MembersCanAdd bool
	// MembersCanMentionAll lets every member mention all the members of a
	// group at once; otherwise only the owner and admins may.
	MembersCanMentionAll bool
}

// MaxNameBytes bounds a group's name.
const MaxNameBytes = 200

// MaxUserID bounds a user ID, as ward's are UUIDs.
const MaxUserID = 128

// MachinePrefix starts the IDs of ward's machines, such as AI agents and
// bots, which ward gives the subject machine_<UUID> so that receivers tell
// them from users, whose IDs are bare UUIDs, without asking ward.
const MachinePrefix = "machine_"

// Machines are the prefixes of the IDs of principals that are not people:
// ward's machines, and any IDs an app's backend gives its own agents, such
// as "agent:". They are members like users, and send, read and are
// mentioned like them, but have no devices to notify.
type Machines []string

// Is reports whether id is a machine's.
func (m Machines) Is(id string) bool {
	return slices.ContainsFunc(m, func(prefix string) bool { return strings.HasPrefix(id, prefix) })
}

// CheckName validates a group's name: 1 to MaxNameBytes of UTF-8 after
// trimming.
func CheckName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > MaxNameBytes || !utf8.ValidString(name) {
		return "", Invalid("name", "name must be 1 to 200 bytes of text")
	}
	return name, nil
}

// CheckClientGroupID validates the client's ID of a group: none, or up to
// MaxClientMsgID characters without spaces.
func CheckClientGroupID(id string) error {
	if id == "" {
		return nil
	}
	return checkClientID("client_group_id", id)
}

// GroupClaim is the group that was first created with a client ID. It
// outlives the group for a while, so that a late retry does not create the
// group again.
type GroupClaim struct {
	ConversationID int64
	// Disbanded says that the group is gone.
	Disbanded bool
}

// CheckUser validates a user ID that a request names.
func CheckUser(field, id string) error {
	if id == "" || len(id) > MaxUserID || strings.ContainsFunc(id, isSpaceOrControl) {
		return Invalid(field, field+" must be a user ID")
	}
	return nil
}

// MaxMembers bounds the largest group that an app may allow, every member of
// which hears of each message, and the users that one request names.
const MaxMembers = 100_000

// Users validates and deduplicates user IDs, leaving out self. More than
// MaxMembers are refused, whatever the app allows.
func Users(field string, ids []string, self string) ([]string, error) {
	if len(ids) > MaxMembers {
		return nil, Invalid(field, field+" must name at most "+strconv.Itoa(MaxMembers)+" users")
	}
	out, seen := make([]string, 0, len(ids)), make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if err := CheckUser(field, id); err != nil {
			return nil, err
		}
		if _, ok := seen[id]; !ok && id != self {
			seen[id] = struct{}{}
			out = append(out, id)
		}
	}
	return out, nil
}

// CanMentionAll reports whether a member of c with role may mention every
// member at once: only in groups, by the owner and admins, or by anyone
// with MembersCanMentionAll.
func (r GroupRules) CanMentionAll(c Conversation, role Role) error {
	if !c.IsGroup() {
		return ErrNotGroup
	}
	if role == Owner || role == Admin || r.MembersCanMentionAll {
		return nil
	}
	return ErrForbidden
}

// CanAdd reports whether a member with role may add members.
func (r GroupRules) CanAdd(role Role) error {
	if role == Owner || role == Admin || r.MembersCanAdd {
		return nil
	}
	return ErrForbidden
}

// Fits reports whether a group of count members may take n more.
func (r GroupRules) Fits(count, n int) error {
	if r.MaxMembers > 0 && count+n > r.MaxMembers {
		return ErrGroupFull
	}
	return nil
}

// CanRemove reports whether a member with role actor may remove one with
// role target.
func CanRemove(actor, target Role) error {
	if !canManage(actor, target) {
		return ErrForbidden
	}
	return nil
}

// CanUpdate reports whether a member with role may rename the group or
// change its picture.
func CanUpdate(role Role) error {
	if role == Owner || role == Admin {
		return nil
	}
	return ErrForbidden
}

// CanSetRole reports whether a member with role actor may give role to a
// member with role target: the owner alone appoints and demotes admins.
func CanSetRole(actor, target, role Role) error {
	if role != Admin && role != Member {
		return Invalid("role", "role must be admin or member")
	}
	if actor != Owner || target == Owner {
		return ErrForbidden
	}
	return nil
}

// Successor returns the member who takes a group over when its owner
// leaves: the admin who joined first, or else the member who joined first.
// Members must be in the order they joined; the leaving owner is skipped.
func Successor(members []Membership, leaving string) (Membership, bool) {
	var first *Membership
	for i := range members {
		m := &members[i]
		if m.UserID == leaving {
			continue
		}
		if m.Role == Admin {
			return *m, true
		}
		if first == nil {
			first = m
		}
	}
	if first == nil {
		return Membership{}, false
	}
	return *first, true
}

// CanSpeak reports whether m, a member of c, may write to c at now: send,
// edit, type and upload. A member silenced until after now may not; when
// the whole group is silenced, only its owner and admins may, unless
// silenced themselves. Reading, recalling one's own messages, marking read
// and leaving stay open.
func (c Conversation) CanSpeak(m Membership, now time.Time) error {
	if m.SilencedUntil.After(now) {
		return ErrMemberSilenced
	}
	if c.SilenceAll && m.Role != Owner && m.Role != Admin {
		return ErrGroupSilenced
	}
	return nil
}

// CanSilence reports whether a member with role actor may silence, or
// let speak again, one with role target: the owner silences admins and
// members, admins silence members, and nobody the owner.
func CanSilence(actor, target Role) error {
	if !canManage(actor, target) {
		return ErrForbidden
	}
	return nil
}
