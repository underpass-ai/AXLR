package application

import (
	"fmt"

	"github.com/underpass-ai/AXLR/tui/domain"
)

// FinalCheckStatus is how a final check that was due ended.
type FinalCheckStatus string

const (
	// FinalCheckPassed: Jev's probability reached the threshold.
	FinalCheckPassed FinalCheckStatus = "passed"
	// FinalCheckDoubted: it did not, and the follow-up turn started.
	FinalCheckDoubted FinalCheckStatus = "doubted"
	// FinalCheckFailed: Jev did not answer, or not with a probability; the
	// answer stands unchecked.
	FinalCheckFailed FinalCheckStatus = "failed"
	// FinalCheckSkipped: Jev was not asked, for Reason.
	FinalCheckSkipped FinalCheckStatus = "skipped"
)

// The reasons a final check that was due is skipped. Until 19 December
// 2026 every skip was silent: runs whose answers most needed the check
// left no line saying it never ran (issue #315).
const (
	// FinalCheckToolCallsSpent: the request has no tool call left, so a
	// follow-up could do nothing the answer did not.
	FinalCheckToolCallsSpent = "tool_calls_spent"
	// FinalCheckRequestsSpent: the execution's budget has no model request
	// left for a follow-up.
	FinalCheckRequestsSpent = "model_requests_spent"
	// FinalCheckPersonDecided: the person denied or cancelled a call of the
	// request, and so decided what it does.
	FinalCheckPersonDecided = "person_decided"
	// FinalCheckJevRefused: Jev's provider refused for good in this console
	// (GuardedJudgement).
	FinalCheckJevRefused = "jev_refused"
	// FinalCheckRequestsOnHost: the session's routing keeps every request on
	// this machine, Jev's questions included.
	FinalCheckRequestsOnHost = "requests_on_host"
	// FinalCheckEvidenceTooLarge: the evidence axlr-v2 sends whole, every
	// tool result in full, exceeds one judgement's state (24 KiB), and the
	// policy cuts nothing to fit: a long turn under axlr-v2 usually ends
	// here.
	FinalCheckEvidenceTooLarge = "evidence_too_large"
	// FinalCheckEvidenceUnreadable: the request's evidence could not be
	// read, such as a call whose arguments are not JSON.
	FinalCheckEvidenceUnreadable = "evidence_unreadable"
)

// finalCheckSkips says each reason in the app log's words.
var finalCheckSkips = map[string]string{
	FinalCheckToolCallsSpent:     "the request has no tool call left for a follow-up",
	FinalCheckRequestsSpent:      "the execution's budget has no model request left",
	FinalCheckPersonDecided:      "the person denied or cancelled a call of the request",
	FinalCheckJevRefused:         "Jev is refused for the rest of this console",
	FinalCheckRequestsOnHost:     "the session's routing keeps its requests on this machine",
	FinalCheckEvidenceTooLarge:   "the request's evidence is too large to send whole (axlr-v2 sends every tool result in full, at most 24 KiB)",
	FinalCheckEvidenceUnreadable: "the request's evidence could not be read",
}

// FinalCheckOutcome is one final check's end: its status, why it was
// skipped (Reason) or how Jev failed (Error), and Jev's probability when
// it answered.
type FinalCheckOutcome struct {
	Status FinalCheckStatus
	Reason string
	Error  string
	Yes    *float64
}

// line is the outcome in the app log, for session id.
func (o FinalCheckOutcome) line(id domain.SessionID) string {
	text := "Jev final check " + string(o.Status)
	switch o.Status {
	case FinalCheckPassed:
		text += fmt.Sprintf(" (%.0f%%)", *o.Yes*100)
	case FinalCheckDoubted:
		text += fmt.Sprintf(" the answer (%.0f%%); the model gets one follow-up", *o.Yes*100)
	case FinalCheckFailed:
		text += ": " + o.Error + "; the answer stands unchecked"
	case FinalCheckSkipped:
		text += ": " + finalCheckSkips[o.Reason]
	}
	return text + " (session " + string(id) + ")"
}

// reportFinalCheck tells how a due final check ended: a line in the app
// log and an event, which `--exec --json` writes as jev.final_check. The
// event is information: an emit that fails does not fail the turn.
func (u ContinueTurnUseCase) reportFinalCheck(s domain.Session, emit func(Event) error, outcome FinalCheckOutcome) {
	if u.Log != nil {
		u.Log(outcome.line(s.ID()))
	}
	if emit != nil {
		_ = emit(Event{Kind: EventFinalCheck, FinalCheck: &outcome})
	}
}

// skipFinalCheck reports a final check that was due as skipped for reason,
// or for a reason of its own that comes first; a check that was not due
// says nothing.
func skipFinalCheck(s domain.Session, u ContinueTurnUseCase, emit func(Event) error, reason string) {
	start, due := finalCheckDue(s, u.Judge)
	if !due {
		return
	}
	if blocked := finalCheckBlocked(s, u.Judge, start); blocked != "" {
		reason = blocked
	}
	u.reportFinalCheck(s, emit, FinalCheckOutcome{Status: FinalCheckSkipped, Reason: reason})
}
