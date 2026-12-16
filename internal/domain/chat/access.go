package chat

import "time"

// AccessMode is an app's policy for direct conversations between users
// that no decision covers.
type AccessMode int8

const (
	// AccessOpen lets every pair talk unless a decision denies it, as lark
	// always did.
	AccessOpen AccessMode = 0
	// AccessRestricted lets a pair talk only once a decision allows it.
	AccessRestricted AccessMode = 1
)

// DirectAccess is the decision of an app's trusted backend on whether a
// pair of users may talk directly. Each decision has a revision that the
// backend chooses and only ever raises, so that one that arrives late
// cannot undo a newer one.
type DirectAccess struct {
	App string
	// Key is the pair's DirectKey.
	Key       string
	Allowed   bool
	Revision  int64
	UpdatedAt time.Time
}

// Permits reports whether a pair may talk under mode and the decision a,
// nil when there is none.
func (mode AccessMode) Permits(a *DirectAccess) bool {
	if a != nil {
		return a.Allowed
	}
	return mode == AccessOpen
}

// CheckDirect returns ErrContactDenied unless mode and a permit the pair
// to talk.
func (mode AccessMode) CheckDirect(a *DirectAccess) error {
	if !mode.Permits(a) {
		return ErrContactDenied
	}
	return nil
}

// Decide applies next to the current decision, nil when there is none, and
// returns the decision in force afterwards and whether next took effect. A
// higher revision replaces the current decision; the same revision with
// the same outcome, a replay, and a lower revision, which arrived late,
// leave it as it is; the same revision with another outcome is a conflict.
func Decide(current *DirectAccess, next DirectAccess) (DirectAccess, bool, error) {
	if next.Revision <= 0 {
		return DirectAccess{}, false, Invalid("revision", "revision must be positive")
	}
	switch {
	case current == nil || next.Revision > current.Revision:
		return next, true, nil
	case next.Revision == current.Revision && next.Allowed != current.Allowed:
		return *current, false, ErrAccessConflict
	}
	return *current, false, nil
}
