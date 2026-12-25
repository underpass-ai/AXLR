package domain

import (
	"errors"
	"time"
)

// SessionInstance is the session's own ceremony instance, axlr_session: one
// turn step per prompt, claimed when the prompt arrives and completed with
// the turn's record, by the console alone (decision D4 of the lifecycle
// integration design). Like the ceremony run it lives beside the snapshot.
type SessionInstance struct {
	// Instance is the ceremony instance id, axlr-session-<session id>, with a
	// suffix for each successor opened when a predecessor's turns ran out.
	Instance string
	// Turns counts the turns completed in this instance.
	Turns int
	// Fence is the live claim of the turn in progress, "" between turns. A
	// fence found at the next claim or at close belongs to an interrupted
	// turn, completed as such before anything else.
	Fence string
	// TurnIndex is the transcript index of the person's prompt the live
	// claim covers.
	TurnIndex int
	// ClaimRequests and ClaimCost are the session's usage ledger at the
	// claim, so the turn's share is the difference at completion.
	ClaimRequests int
	ClaimCost     float64
	// Closed is true once the instance reached DONE or ABANDONED.
	Closed bool
	// LastRecord is the JSON of the last turn record the console wrote,
	// for /session.
	LastRecord string
	// Unavailable is why no instance could be opened (the orchestrator not connected,
	// the definition not published, the engine refusing); the console says
	// it once and tries again at the next prompt.
	Unavailable string
	// Pending are memory turn entries, as JSON, that memory did not take when the
	// turn ended (the engine down, a refusal); the console retries them at
	// the next turn end and at close, oldest first.
	Pending []string
	// Recalled is the intent the console last woke memory for; "" before
	// the first prompt's recall.
	Recalled string
	// OperationID, ClaimAttempt, ClaimedAt and LeaseMS describe the live
	// claim for the host reports and the lease renewal (decision H5);
	// Reported is the time of the last report and Reports their count on
	// this instance.
	OperationID  string
	ClaimAttempt int
	ClaimedAt    time.Time
	LeaseMS      int64
	Reported     time.Time
	Reports      int
	// ClaimIncarnation is the console incarnation that made the live claim
	// (install id and run token); another incarnation finding it declares
	// a handoff (decision H6).
	ClaimIncarnation string
	// Predecessor is the session this one continues (decision D10): its
	// memory is recalled at the first prompt and its instance named as the
	// predecessor of this one.
	Predecessor SessionID
	// RecalledMemories are the project memories the last recall exposed,
	// "ref text" per line, bounded; Jev reads them to say what a settled
	// turn supersedes (decision F5).
	RecalledMemories []string
	// Settled are the memories Jev settled for the session's turns, by the
	// prompt each turn began with, the latest MaxSettledMemories: /undo
	// offers to close a turn's with its files (until 30 November 2026 only
	// the model's axlr_remember memories were offered, issue #262).
	Settled []SettledMemory
	// Handoff is the console note the session's first prompt carries: what
	// the predecessor did for the request this session continues.
	Handoff string
	// Continuations counts the sessions in a row that reached the context
	// cap on the same request, this one being the last.
	Continuations int
}

// MaxHandoffBytes bounds Handoff.
const MaxHandoffBytes = 8 << 10

// MaxContinuations is how many sessions in a row may continue one request:
// one that keeps reaching the context cap would open sessions for ever.
const MaxContinuations = 4

// MaxSessionRecordBytes bounds LastRecord.
const MaxSessionRecordBytes = 16 << 10

// MaxPendingEntries bounds Pending; beyond it the oldest entry is dropped
// and the loss logged.
const MaxPendingEntries = 50

func (i SessionInstance) Validate() error {
	// A session with memory and no orchestrator keeps only the recall
	// cadence: until KMP 1.0 its memory context carried the record.
	if i.Instance == "" && i.Unavailable == "" && i.Recalled == "" && i.Predecessor == "" {
		return errors.New("session instance needs an id, a reason it is unavailable, a recall or a predecessor")
	}
	if i.Predecessor != "" {
		if _, err := NewSessionID(string(i.Predecessor)); err != nil {
			return errors.New("session instance predecessor: " + err.Error())
		}
	}
	if i.Turns < 0 || i.TurnIndex < 0 || i.ClaimRequests < 0 || i.ClaimCost < 0 || i.LeaseMS < 0 || i.Reports < 0 || i.ClaimAttempt < 0 || i.Continuations < 0 {
		return errors.New("invalid session instance counters")
	}
	if len(i.LastRecord) > MaxSessionRecordBytes {
		return errors.New("session record is too large")
	}
	if len(i.Handoff) > MaxHandoffBytes {
		return errors.New("session handoff is too large")
	}
	if len(i.Pending) > MaxPendingEntries {
		return errors.New("too many pending session entries")
	}
	return nil
}

// Instance is the session's MADE instance, if the console opened one or
// recorded why it could not.
func (s Session) Instance() (SessionInstance, bool) {
	if s.state.Instance == nil {
		return SessionInstance{}, false
	}
	copied := *s.state.Instance
	copied.Pending = append([]string(nil), copied.Pending...)
	copied.RecalledMemories = append([]string(nil), copied.RecalledMemories...)
	return copied, true
}

// SetInstance records the session's MADE instance.
func (s *Session) SetInstance(instance SessionInstance) error {
	if err := instance.Validate(); err != nil {
		return err
	}
	copied := instance
	copied.Pending = append([]string(nil), instance.Pending...)
	s.state.Instance = &copied
	return nil
}

// TakeHandoff returns the predecessor's handoff once, for the session's
// first prompt.
func (s *Session) TakeHandoff() string {
	if s.state.Instance == nil || s.state.Instance.Handoff == "" {
		return ""
	}
	copied := *s.state.Instance
	handoff := copied.Handoff
	copied.Handoff = ""
	s.state.Instance = &copied
	return handoff
}
