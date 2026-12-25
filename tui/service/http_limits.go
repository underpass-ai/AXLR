package service

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// sessionLimits is what GetLimits answers: the service's limits as they
// apply to one session, and its ledger's known cost.
func (s *Server) sessionLimits(id domain.SessionID, ledger domain.UsageLedger) map[string]any {
	calls := s.deps.Start.Continue.TurnToolCalls
	if calls <= 0 {
		calls = domain.MaxTurnToolCalls
	}
	maximum := s.deps.Start.Continue.MaxSessionUSD
	limits := map[string]any{
		"session_id": id, "turn_tool_calls": calls,
		"max_session_usd": nil, "limit_usd": nil,
		"granted_usd": ledger.Raised, "spent_usd": ledger.Cost, "exhausted": ledger.Exhausted(maximum),
		"requests": ledger.Requests, "requests_without_cost": ledger.Requests - ledger.CostRequests,
	}
	if maximum > 0 {
		limits["max_session_usd"], limits["limit_usd"] = maximum, ledger.Limit(maximum)
	}
	return limits
}

// handleGetLimits reads the limits a session runs under and what it is known
// to have spent.
func (s *Server) handleGetLimits(w http.ResponseWriter, r *http.Request) {
	if !requireRole(w, r, "session_client") {
		return
	}
	session, ok := s.ownedSession(w, r)
	if !ok {
		return
	}
	ledger, err := s.base.LoadUsage(r.Context(), session.ID())
	if err != nil {
		writeError(w, requestID(r), 500, "storage_error", "unable to read usage")
		return
	}
	writeJSON(w, 200, s.sessionLimits(session.ID(), ledger))
}

// handleGrantSessionBudget allows a session more dollars. As with a call's
// decision, any approver may, owner or not.
func (s *Server) handleGrantSessionBudget(w http.ResponseWriter, r *http.Request) {
	if !requireRole(w, r, "approver") {
		return
	}
	key, ok := requireKey(w, r)
	if !ok {
		return
	}
	var input struct {
		USD float64 `json:"usd"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	id, err := domain.NewSessionID(r.PathValue("id"))
	if err != nil {
		writeError(w, requestID(r), 400, "invalid_id", "invalid session ID")
		return
	}
	grant := application.GrantSessionBudgetUseCase{Usage: s.base, MaxSessionUSD: s.deps.Start.Continue.MaxSessionUSD}
	if err := grant.Check(input.USD); errors.Is(err, application.ErrNoSessionLimit) {
		writeError(w, requestID(r), 409, "invalid_state", err.Error())
		return
	} else if err != nil {
		writeError(w, requestID(r), 422, "invalid_budget", err.Error())
		return
	}
	session, err := s.loadSession(r.Context(), string(id))
	if isNotFound(err) {
		writeError(w, requestID(r), 404, "not_found", "session not found")
		return
	}
	if err != nil {
		writeError(w, requestID(r), 500, "storage_error", "unable to load session")
		return
	}
	body, _ := json.Marshal(input)
	op, err := newID()
	if err != nil {
		writeError(w, requestID(r), 500, "internal_error", "unable to grant budget")
		return
	}
	// A replay waits for the grant it repeats, so it reads how that ended.
	s.grants.Lock()
	defer s.grants.Unlock()
	// The key is claimed before the ledger moves: a crash in between loses
	// the grant, which a new key repeats, and never grants it twice.
	op, duplicate, err := s.keys.Claim(principal(r).ID, key, r.Method, r.URL.Path, body, op)
	if errors.Is(err, errIdempotencyConflict) {
		writeError(w, requestID(r), 409, "idempotency_conflict", "key already used for another request")
		return
	}
	if err != nil {
		writeError(w, requestID(r), 500, "storage_error", "unable to save grant intent")
		return
	}
	var ledger domain.UsageLedger
	if duplicate {
		// Only a grant the journal has was made. Until 25 December 2026 the
		// retry of one whose audit or ledger write failed answered 200 with
		// nothing granted.
		granted, readErr := s.budgetGranted(string(id), op)
		if readErr != nil {
			writeError(w, requestID(r), 500, "storage_error", "unable to read events")
			return
		}
		if !granted {
			writeError(w, requestID(r), 409, "grant_incomplete", "this key's grant did not complete; read the session's limits and, if they did not change, grant again with a new key")
			return
		}
		ledger, err = s.base.LoadUsage(r.Context(), id)
	} else {
		if err := s.audit.Append(auditRecord{Principal: principal(r).ID, RequestID: requestID(r), Action: "budget.grant", Status: "accepted", SessionID: string(id), OperationID: op, USD: input.USD}); err != nil {
			writeError(w, requestID(r), 500, "storage_error", "unable to audit grant")
			return
		}
		ledger, err = grant.Execute(r.Context(), id, input.USD)
	}
	if err != nil {
		writeError(w, requestID(r), 500, "storage_error", "unable to update usage")
		return
	}
	limits := s.sessionLimits(id, ledger)
	if !duplicate {
		s.journal(string(id), op, "budget.granted", correlated(map[string]any{"usd": input.USD, "limit_usd": limits["limit_usd"], "spent_usd": ledger.Cost}, &session))
	}
	writeJSON(w, 200, limits)
}

// budgetGranted reports a grant the session's journal has.
func (s *Server) budgetGranted(id, op string) (bool, error) {
	history, _, err := s.events.Read(id, 0)
	if err != nil {
		return false, err
	}
	for _, event := range history {
		if event.OperationID == op && event.Type == "budget.granted" {
			return true, nil
		}
	}
	return false, nil
}

// journalSpentLimit says that max_session_usd refused the operation's next
// model request, before the operation.failed that ends it.
func (s *Server) journalSpentLimit(id, op string, err error, session *domain.Session) {
	var spent *domain.SessionBudgetError
	if errors.As(err, &spent) {
		_, _ = s.events.Append(id, op, "budget.exhausted", correlated(map[string]any{"limit_usd": spent.Limit, "spent_usd": spent.Spent}, session))
	}
}
