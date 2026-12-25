package service

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/underpass-ai/AXLR/tui/domain"
)

// recoverSessions persists the restart transition once. A later restart also
// repairs a journal event if the process stopped after saving the snapshot.
func recoverSessions(sessions *sessionStore, events *eventStore) error {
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
			return err
		}
		terminal, journaled := false, false
		for _, event := range history {
			if event.OperationID != state.OperationID {
				continue
			}
			journaled = true
			switch event.Type {
			case "turn.completed", "turn.interrupted", "approval.required", "operation.failed":
				terminal = true
			}
		}
		if session.Status() == domain.StatusComplete && !journaled {
			// A finished turn whose events are gone needs no end.
			continue
		}
		if !terminal {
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
func recoverClaims(keys *idempotencyStore, calls *callStore, events *eventStore) error {
	records, err := keys.Records()
	if err != nil {
		return err
	}
	for _, record := range records {
		if _, err := domain.NewSessionID(record.Resource); err != nil {
			return err
		}
		if record.Path == "/v1/tool-calls" {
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
		if len(parts) < 5 || parts[0] != "" || parts[1] != "v1" || parts[2] != "sessions" || !((len(parts) == 5 && parts[4] == "turns") || (len(parts) == 6 && parts[4] == "approvals")) {
			continue
		}
		if _, err := domain.NewSessionID(parts[3]); err != nil {
			return err
		}
		history, _, err := events.Read(parts[3], 0)
		if err != nil {
			return err
		}
		terminal := false
		for _, event := range history {
			if event.OperationID != record.Resource {
				continue
			}
			switch event.Type {
			case "turn.completed", "turn.interrupted", "approval.required", "operation.failed":
				terminal = true
			}
		}
		if !terminal {
			if _, err := events.Append(parts[3], record.Resource, "operation.failed", map[string]any{"code": "interrupted_before_start"}); err != nil {
				return err
			}
		}
	}
	return nil
}
