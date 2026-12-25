package service

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/underpass-ai/AXLR/tui/domain"
)

// operationEnds are the events that end an operation: nothing follows one of
// them but session.closed. approval.required leaves the turn waiting; the
// others end it too. session.continued ends the operation of a capped session,
// whose turn goes on in its successor: until 25 December 2026 it was not
// counted, and each restart gave that operation a second end.
var operationEnds = map[string]bool{"turn.completed": true, "turn.interrupted": true, "approval.required": true, "operation.failed": true, "session.continued": true}

// operationState reads what the journal says of one operation: whether it has
// any event and whether one of them ended it.
func operationState(history []Event, op string) (journaled, ended bool) {
	for _, event := range history {
		if event.OperationID == op {
			journaled = true
			ended = ended || operationEnds[event.Type]
		}
	}
	return journaled, ended
}

// unreadableJournals reports each session whose journal cannot be read, once.
// The others start: until 25 December 2026 one such journal stopped the whole
// service.
type unreadableJournals struct {
	log  func(string)
	seen map[string]bool
}

func newUnreadableJournals(log func(string)) *unreadableJournals {
	return &unreadableJournals{log: log, seen: map[string]bool{}}
}

func (u *unreadableJournals) report(id string, err error) {
	if !u.seen[id] {
		u.seen[id] = true
		u.log("session " + id + " cannot be used until its event journal is repaired: " + err.Error())
	}
}

// recoverSessions persists the restart transition once. A later restart also
// repairs a journal event if the process stopped after saving the snapshot.
func recoverSessions(sessions *sessionStore, events *eventStore, unreadable *unreadableJournals) error {
	ctx := context.Background()
	summaries, err := sessions.List(ctx)
	if err != nil {
		return err
	}
	for _, summary := range summaries {
		session, err := sessions.Load(ctx, summary.ID)
		if err != nil {
			return err
		}
		state := session.Export()
		if state.Status == domain.StatusStreaming || state.Status == domain.StatusApproval {
			if err := session.PauseTurn(); err != nil {
				return err
			}
			if err := sessions.Save(ctx, session); err != nil {
				return err
			}
		}
		kind := map[domain.SessionStatus]string{domain.StatusInterrupted: "turn.interrupted", domain.StatusComplete: "turn.completed"}[session.Status()]
		if state.OperationID == "" || kind == "" {
			continue
		}
		history, _, err := events.Read(string(state.ID), 0)
		if err != nil {
			unreadable.report(string(state.ID), err)
			continue
		}
		journaled, ended := operationState(history, state.OperationID)
		if session.Status() == domain.StatusComplete && !journaled {
			// A finished turn whose events are gone needs no end.
			continue
		}
		if !ended {
			// The turn stopped, or its answer was saved and the process
			// ended during what follows it (Jev's check, the memory).
			if _, err := events.Append(string(state.ID), state.OperationID, kind, correlated(map[string]any{"status": session.Status()}, &session)); err != nil {
				return err
			}
		}
	}
	return nil
}

// recoverClaims makes a persisted key with no corresponding resource visible
// as an interrupted intent. Such a request was never handed to a worker.
func recoverClaims(keys *idempotencyStore, calls *callStore, events *eventStore, unreadable *unreadableJournals) error {
	records, err := keys.Records()
	if err != nil {
		return err
	}
	for _, record := range records {
		if _, err := domain.NewSessionID(record.Resource); err != nil {
			return err
		}
		if record.Path == "/v1/tool-calls" || record.Path == "/v1/catalog-installs" {
			if _, err := calls.Load(record.Resource); errors.Is(err, os.ErrNotExist) {
				if err := calls.Save(toolCall{ID: record.Resource, Owner: record.Principal, Tool: "unavailable", Status: "cancelled", Revision: 1, Result: &domain.ToolOutcome{Content: "call intent was interrupted before persistence", IsError: true}}); err != nil {
					return err
				}
			} else if err != nil {
				return err
			}
			continue
		}
		parts := strings.Split(record.Path, "/")
		if len(parts) < 5 || parts[0] != "" || parts[1] != "v1" || parts[2] != "sessions" || !((len(parts) == 5 && (parts[4] == "turns" || parts[4] == "ceremony")) || (len(parts) == 6 && parts[4] == "approvals")) {
			continue
		}
		if _, err := domain.NewSessionID(parts[3]); err != nil {
			return err
		}
		history, _, err := events.Read(parts[3], 0)
		if err != nil {
			unreadable.report(parts[3], err)
			continue
		}
		if _, ended := operationState(history, record.Resource); !ended {
			if _, err := events.Append(parts[3], record.Resource, "operation.failed", map[string]any{"code": "interrupted_before_start"}); err != nil {
				return err
			}
		}
	}
	return nil
}
