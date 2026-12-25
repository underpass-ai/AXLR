package domain

import "time"

// SessionCursor is a place in the list of saved sessions, newest first: the
// last session already listed.
type SessionCursor struct {
	UpdatedAt time.Time
	ID        SessionID
}

// CursorOf is the place just after a listed session.
func CursorOf(s SessionSummary) SessionCursor {
	return SessionCursor{UpdatedAt: s.UpdatedAt, ID: s.ID}
}

// IsZero reports the start of the list.
func (c SessionCursor) IsZero() bool { return c.ID == "" }

// Before reports that c comes before other in the list: saved later, or at
// the same instant with the smaller ID.
func (c SessionCursor) Before(other SessionCursor) bool {
	if !c.UpdatedAt.Equal(other.UpdatedAt) {
		return c.UpdatedAt.After(other.UpdatedAt)
	}
	return c.ID < other.ID
}
