package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/adapters/contract"
	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
)

func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	if !requireRole(w, r, "session_client") {
		return
	}
	var input struct {
		Model       string          `json:"model"`
		Policy      json.RawMessage `json:"policy"`
		Budget      json.RawMessage `json:"budget"`
		Sandbox     json.RawMessage `json:"sandbox"`
		Routing     json.RawMessage `json:"routing"`
		Skills      json.RawMessage `json:"skills"`
		Correlation json.RawMessage `json:"correlation"`
		Mode        string          `json:"mode"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	routing := s.deps.Routing
	if given(input.Routing) {
		parsed, err := contract.ParseExecutionRouting(input.Routing)
		if err != nil {
			writeError(w, requestID(r), 422, "invalid_routing", "invalid routing: "+err.Error())
			return
		}
		routing = &parsed
	}
	if input.Model == "" && routing != nil {
		// A session under a routing may leave its model out: its first
		// candidate is the session's own.
		input.Model = string(routing.Candidates()[0])
	}
	model, err := root.NewModelID(input.Model)
	if err != nil {
		writeError(w, requestID(r), 422, "invalid_model", "invalid model")
		return
	}
	var mode domain.WorkMode
	if input.Mode != "" {
		if mode, err = policyMode(input.Mode); err != nil {
			writeError(w, requestID(r), 422, "invalid_mode", err.Error())
			return
		}
	}
	var policy *domain.ExecutionPolicy
	if given(input.Policy) {
		parsed, err := contract.ParseExecutionPolicy(input.Policy)
		if err != nil {
			writeError(w, requestID(r), 422, "invalid_policy", "invalid policy: "+err.Error())
			return
		}
		policy = &parsed
	}
	var budget *domain.ExecutionBudget
	if given(input.Budget) {
		parsed, err := contract.ParseExecutionBudget(input.Budget)
		if err != nil {
			writeError(w, requestID(r), 422, "invalid_budget", "invalid budget: "+err.Error())
			return
		}
		budget = &parsed
	}
	var sandbox *domain.ExecutionSandbox
	if given(input.Sandbox) {
		parsed, err := contract.ParseExecutionSandbox(input.Sandbox)
		if err != nil {
			writeError(w, requestID(r), 422, "invalid_sandbox", "invalid sandbox: "+err.Error())
			return
		}
		// A sandbox this host cannot give is refused with the session,
		// before any turn: never a weaker one.
		err = errors.New("this service cannot confine an execution's commands")
		if s.deps.ProbeSandbox != nil {
			_, err = s.deps.ProbeSandbox(r.Context(), parsed)
		}
		if err != nil {
			writeError(w, requestID(r), 422, "sandbox_unavailable", "the sandbox is unavailable here: "+err.Error())
			return
		}
		sandbox = &parsed
	}
	var skills *domain.ExecutionSkills
	if given(input.Skills) {
		wire, err := contract.ParseExecutionSkills(input.Skills)
		if err != nil {
			writeError(w, requestID(r), 422, "invalid_skills", "invalid skills: "+err.Error())
			return
		}
		requests := make([]application.SkillRequest, 0, len(wire))
		for _, pin := range wire {
			requests = append(requests, application.SkillRequest{Catalog: pin.Catalog, Name: pin.Name, Version: pin.Version})
		}
		// A pin this service has not installed is refused with the
		// session: an execution never installs.
		pins, err := application.ResolveSkillPins(r.Context(), s.deps.Skills, requests)
		if errors.Is(err, domain.ErrSkillsUnavailable) {
			writeError(w, requestID(r), 422, "skills_unavailable", err.Error())
			return
		}
		if err != nil {
			writeError(w, requestID(r), 422, "invalid_skills", "invalid skills: "+err.Error())
			return
		}
		skills = &pins
	}
	var correlation *domain.ExecutionCorrelation
	if given(input.Correlation) {
		parsed, err := contract.ParseExecutionCorrelation(input.Correlation)
		if err != nil {
			writeError(w, requestID(r), 422, "invalid_correlation", "invalid correlation: "+err.Error())
			return
		}
		correlation = &parsed
	}
	id, err := newID()
	if err != nil {
		writeError(w, requestID(r), 500, "internal_error", "unable to create session")
		return
	}
	session, err := domain.NewSession(domain.SessionID(id), domain.Workspace(s.Config.Workspace), model)
	if err != nil {
		writeError(w, requestID(r), 500, "internal_error", "unable to create session")
		return
	}
	session.SetServiceMetadata(principal(r).ID, 0, "")
	if policy != nil {
		if err := session.SetPolicy(*policy); err != nil {
			writeError(w, requestID(r), 422, "invalid_policy", "invalid policy: "+err.Error())
			return
		}
	}
	if budget != nil {
		// The execution begins with its session: its seconds count from
		// here, in this session and the successors a cap opens.
		if err := session.SetBudget(*budget, time.Now(), domain.UsageLedger{}); err != nil {
			writeError(w, requestID(r), 422, "invalid_budget", "invalid budget: "+err.Error())
			return
		}
	}
	if correlation != nil {
		if err := session.SetCorrelation(*correlation); err != nil {
			writeError(w, requestID(r), 422, "invalid_correlation", "invalid correlation: "+err.Error())
			return
		}
	}
	if skills != nil {
		if err := session.SetSkills(*skills); err != nil {
			writeError(w, requestID(r), 422, "invalid_skills", "invalid skills: "+err.Error())
			return
		}
	}
	if sandbox != nil {
		if err := session.SetSandbox(*sandbox); err != nil {
			writeError(w, requestID(r), 422, "invalid_sandbox", "invalid sandbox: "+err.Error())
			return
		}
	}
	if routing != nil {
		if err := session.SetRouting(*routing); err != nil {
			writeError(w, requestID(r), 422, "invalid_routing", "invalid routing: "+err.Error())
			return
		}
	}
	if input.Mode != "" {
		if err := session.SetMode(mode); err != nil {
			writeError(w, requestID(r), 422, "invalid_mode", "invalid mode: "+err.Error())
			return
		}
	}
	if denied := s.deniedModel(session); denied != "" {
		writeError(w, requestID(r), 422, "invalid_model", modelNotAllowed(denied))
		return
	}
	if err := s.sessions.Save(r.Context(), session); err != nil {
		writeError(w, requestID(r), 500, "storage_error", "unable to save session")
		return
	}
	writeJSON(w, 201, map[string]any{"id": id, "model": model, "status": domain.StatusIdle, "revision": 1})
}

func (s *Server) ownedSession(w http.ResponseWriter, r *http.Request) (domain.Session, bool) {
	session, err := s.loadSession(r.Context(), r.PathValue("id"))
	if err != nil {
		if _, bad := domain.NewSessionID(r.PathValue("id")); bad != nil {
			writeError(w, requestID(r), 400, "invalid_id", "invalid session ID")
		} else if isNotFound(err) {
			writeError(w, requestID(r), 404, "not_found", "session not found")
		} else {
			writeError(w, requestID(r), 500, "storage_error", "unable to load session")
		}
		return domain.Session{}, false
	}
	if session.Export().Owner != principal(r).ID && !principal(r).Can("admin") {
		writeError(w, requestID(r), 403, "forbidden", "session belongs to another principal")
		return domain.Session{}, false
	}
	return session, true
}

func (s *Server) handleGetSession(w http.ResponseWriter, r *http.Request) {
	if !requireRole(w, r, "session_client") {
		return
	}
	session, ok := s.ownedSession(w, r)
	if !ok {
		return
	}
	state := session.Export()
	last, _, err := s.events.Read(string(state.ID), 0)
	if err != nil {
		writeError(w, requestID(r), 500, "storage_error", "unable to read events")
		return
	}
	writeJSON(w, 200, map[string]any{"id": state.ID, "title": s.sessionTitle(r.Context(), session), "mode": session.Mode(), "model": state.Model, "status": state.Status, "revision": state.Revision, "operation_id": state.OperationID, "last_sequence": len(last), "messages": state.Messages, "pending": session.Pending(), "result": s.executionResult(session, ""), "receipt": s.executionReceipt(session), "policy": executionPolicy(session), "budget": executionBudget(session), "sandbox": executionSandbox(session), "skills": executionSkills(session), "routing": executionRouting(session), "correlation": executionCorrelation(session)})
}

func (s *Server) handleStartTurn(w http.ResponseWriter, r *http.Request) {
	if !requireRole(w, r, "session_client") {
		return
	}
	key, ok := requireKey(w, r)
	if !ok {
		return
	}
	var input struct {
		Prompt           string `json:"prompt"`
		ExpectedRevision uint64 `json:"expected_revision"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	prompt, err := root.NewText(input.Prompt)
	if err != nil || prompt == "" {
		writeError(w, requestID(r), 422, "invalid_prompt", "prompt is required")
		return
	}
	body, _ := json.Marshal(input)
	s.startTurn(w, r, turnRequest{key: key, body: body, prompt: prompt, revision: input.ExpectedRevision})
}

// turnRequest is a turn a client asked for: a prompt, or the brief of the
// ceremony that starts with it.
type turnRequest struct {
	key      string
	body     []byte
	prompt   root.Text
	revision uint64
	// ceremony is the mode whose ceremony this turn starts; empty for a
	// prompt.
	ceremony domain.WorkMode
}

// startTurn accepts a turn once and runs it in the background.
func (s *Server) startTurn(w http.ResponseWriter, r *http.Request, turn turnRequest) {
	id := r.PathValue("id")
	if _, err := domain.NewSessionID(id); err != nil {
		writeError(w, requestID(r), 400, "invalid_id", "invalid session ID")
		return
	}
	accepted := func(op string) {
		writeJSON(w, 202, map[string]any{"operation_id": op, "session_id": id, "status": "accepted", "events_url": "/v1/sessions/" + id + "/events"})
	}
	session, unlock, ok := s.lockForOperation(w, r, turn.key, turn.body, func() (domain.Session, bool) { return s.ownedSession(w, r) }, accepted)
	if !ok {
		return
	}
	defer unlock()
	if turn.revision != session.Export().Revision {
		writeError(w, requestID(r), 409, "stale_revision", "session revision changed")
		return
	}
	if session.Status() != domain.StatusIdle && session.Status() != domain.StatusComplete && session.Status() != domain.StatusInterrupted || len(session.Pending()) != 0 {
		writeError(w, requestID(r), 409, "invalid_state", "session is not ready for a turn")
		return
	}
	if denied := s.deniedModel(session); denied != "" {
		// The list may have changed since the session was created.
		writeError(w, requestID(r), 422, "invalid_model", modelNotAllowed(denied))
		return
	}
	if turn.ceremony != "" && !s.ceremonyStarts(w, r, session, turn.ceremony) {
		return
	}
	op, err := newID()
	if err != nil {
		writeError(w, requestID(r), 500, "internal_error", "unable to start operation")
		return
	}
	resource, duplicate, err := s.keys.Claim(principal(r).ID, turn.key, r.Method, r.URL.Path, turn.body, op)
	if errors.Is(err, errIdempotencyConflict) {
		writeError(w, requestID(r), 409, "idempotency_conflict", "key already used for a different request")
		return
	}
	if err != nil {
		writeError(w, requestID(r), 500, "storage_error", "unable to save operation")
		return
	}
	if duplicate {
		accepted(resource)
		return
	}
	ctx, cancel := context.WithCancel(s.root)
	if _, err := s.events.Append(id, resource, "operation.accepted", correlated(map[string]any{"status": "accepted"}, &session)); err != nil {
		cancel()
		writeError(w, requestID(r), 500, "storage_error", "unable to save operation intent")
		return
	}
	s.registerOperation(id, cancel)
	if !s.startBackground(func() { s.runTurn(ctx, id, resource, principal(r).ID, requestID(r), turn.prompt, turn.ceremony) }) {
		cancel()
		s.finishOperation(id)
		writeError(w, requestID(r), 503, "server_stopping", "server is stopping")
		return
	}
	accepted(resource)
}

func (s *Server) runTurn(ctx context.Context, id, op, actor, request string, prompt root.Text, ceremony domain.WorkMode) {
	lock := s.sessionLock(id)
	lock.Lock()
	defer lock.Unlock()
	// Read whatever became of the operation: one cancelled before its turn
	// begins is interrupted, not a session that cannot be read.
	session, err := s.loadSession(context.WithoutCancel(ctx), id)
	if err != nil {
		s.finishWith(id, op, "operation.failed", map[string]string{"code": "storage_error"})
		return
	}
	session.SetServiceMetadata(session.Export().Owner, session.Export().Revision, op)
	before := len(session.Messages())
	batch := newEventBatcher(s, id, op, actor, request, &session)
	if ceremony != "" {
		// Saved with the ceremony's first step, or not at all: a ceremony
		// that cannot begin leaves the session in its mode.
		if err := session.SetMode(ceremony); err != nil {
			s.finishWith(id, op, "operation.failed", correlated(map[string]any{"code": "operation_failed"}, &session))
			return
		}
	}
	err = errors.Join(s.deps.Start.Execute(ctx, &session, prompt, batch.Emit), batch.Flush())
	if capped, ok := application.IsContextCap(err); ok {
		s.continueCapped(capped, op, actor, request)
		s.finishOperation(id)
		return
	}
	s.journalSpentLimit(id, op, err, &session)
	if len(session.Messages()) == before {
		s.endUnbegun(id, op, err, &session)
		return
	}
	s.endOperation(id, op, batch.ended, err, &session)
}

// endUnbegun ends an operation that stopped before its turn began: the
// execution's budget was spent already, or it was cancelled or failed first.
// The session still stands where an earlier turn left it, so neither its
// status nor its answer is the operation's: until 25 December 2026 such a
// turn ended with turn.completed and the answer of the turn before, or, in an
// idle session, with no event.
func (s *Server) endUnbegun(id, op string, err error, session *domain.Session) {
	kind, payload := "turn.interrupted", map[string]any{"status": domain.StatusInterrupted}
	status, text := domain.ExecutionInterrupted, ""
	var stop *domain.BudgetExceededError
	switch {
	case errors.As(err, &stop):
		status, text = domain.ExecutionBudgetExceeded, stop.Error()
	case !errors.Is(err, context.Canceled):
		kind, payload = "operation.failed", map[string]any{"code": "operation_failed"}
		status, text = domain.ExecutionFailed, "operation_failed"
	}
	result := s.executionResult(*session, "operation_failed")
	result.Status, result.Error, result.Answer, result.Pending = string(status), text, "", nil
	payload["result"] = result
	s.finishWith(id, op, kind, correlated(payload, session))
}

// endOperation journals the one event that ends an operation and lets the
// session take the next, in one step: a client that reads the event can send
// its next turn at once. Nothing touches s.operations for this session after
// it, or the next operation would lose its entry. ended is the state the last
// turn stopped in, the session's own when the loop did not say, and err what
// the use case returned.
//
//   - operation.failed: the operation failed, whatever state it left the turn
//     in; a budget's end is no failure, nor is a cancellation.
//   - approval.required: a call waits for a decision. The loop's approval
//     state comes before its policy approves a call by itself, so only the
//     operation's end tells a call that waits from one that runs.
//   - turn.completed, turn.interrupted: the last turn ended so.
//
// The last three carry the execution's result read from session.
func (s *Server) endOperation(id, op string, ended domain.SessionStatus, err error, session *domain.Session) {
	switch cancelled := errors.Is(err, context.Canceled); {
	case err != nil && !budgetStopped(err) && !cancelled:
		s.finishWith(id, op, "operation.failed", correlated(map[string]any{"code": "operation_failed", "result": s.executionResult(*session, "operation_failed")}, session))
		return
	case cancelled && session.Status() != domain.StatusComplete:
		ended = domain.StatusInterrupted
	case session.Status() == domain.StatusApproval && len(session.Pending()) > 0:
		ended = domain.StatusApproval
	case ended == "":
		ended = session.Status()
	}
	kind := map[domain.SessionStatus]string{domain.StatusApproval: "approval.required", domain.StatusComplete: "turn.completed", domain.StatusInterrupted: "turn.interrupted"}[ended]
	if kind == "" {
		// Stopped in a state that ends no turn: the client is told all the same.
		kind, ended = "turn.interrupted", domain.StatusInterrupted
	}
	payload := map[string]any{"status": ended}
	if result := s.executionResult(*session, ""); result != nil {
		payload["result"] = result
	}
	s.finishWith(id, op, kind, correlated(payload, session))
}

// recordApplicationEvent journals one event of the loop. A state event
// journals nothing: endOperation writes the one that ends the operation.
func (s *Server) recordApplicationEvent(id, op, actor, request string, e application.Event, session *domain.Session) error {
	if e.Kind == application.EventToolExecutionStarted {
		return s.recordAutomaticApproval(id, op, actor, request, e.Tool, session)
	}
	kind := ""
	var payload any = map[string]any{}
	switch e.Kind {
	case application.EventStreamStart:
		kind = "turn.started"
		payload = map[string]any{"status": "running"}
	case application.EventTextDelta:
		kind = "text.delta"
		payload = map[string]any{"text": e.Text}
	case application.EventToolActivity:
		if e.Tool.Outcome == nil {
			kind = "tool.requested"
		} else {
			kind = "tool.completed"
		}
		payload = map[string]any{"call_id": e.Tool.Call.ID, "tool": e.Tool.Call.Name, "decision": e.Tool.Decision, "outcome": e.Tool.Outcome}
	case application.EventModelRouted:
		kind = "model.routed"
		fields := map[string]any{"model": e.Model, "route": e.Route}
		if e.RouteFrom != "" {
			fields["from"], fields["error"] = e.RouteFrom, e.RouteError
		}
		payload = fields
	case application.EventFinalCheck:
		kind = "jev.final_check"
		fields := map[string]any{"status": e.FinalCheck.Status}
		if e.FinalCheck.Reason != "" {
			fields["reason"] = e.FinalCheck.Reason
		}
		if e.FinalCheck.Error != "" {
			fields["error"] = e.FinalCheck.Error
		}
		payload = fields
	}
	if kind == "" {
		return nil
	}
	if fields, ok := payload.(map[string]any); ok {
		payload = correlated(fields, session)
	}
	if _, err := s.events.Append(id, op, kind, payload); err != nil {
		return err
	}
	if kind == "tool.completed" {
		// A delivery is journaled as an artifact after its call's outcome.
		if artifact, delivered := domain.ArtifactOf(domain.SessionID(id), e.Tool); delivered {
			if _, err := s.events.Append(id, op, "artifact", correlated(map[string]any{"call_id": e.Tool.Call.ID, "artifact": contract.ExecutionArtifact(artifact)}, session)); err != nil {
				return err
			}
		}
	}
	if kind == "tool.requested" || kind == "tool.completed" {
		return s.audit.Append(auditRecord{Principal: actor, RequestID: request, Action: kind, Tool: string(e.Tool.Call.Name), Decision: string(e.Tool.Decision), Status: kind, SessionID: id, CallID: string(e.Tool.Call.ID), OperationID: op})
	}
	return nil
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	if !requireRole(w, r, "session_client") {
		return
	}
	select {
	case s.streamSlots <- struct{}{}:
		defer func() { <-s.streamSlots }()
	default:
		writeError(w, requestID(r), 429, "too_many_streams", "too many event streams")
		return
	}
	_, ok := s.ownedSession(w, r)
	if !ok {
		return
	}
	if !strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
		writeError(w, requestID(r), 400, "invalid_accept", "text/event-stream is required")
		return
	}
	query := r.URL.Query().Get("after")
	if query == "" {
		query = r.Header.Get("Last-Event-ID")
	}
	var after uint64
	if query != "" {
		n, err := strconv.ParseUint(query, 10, 64)
		if err != nil {
			writeError(w, requestID(r), 400, "invalid_cursor", "event cursor must be an integer")
			return
		}
		after = n
	}
	id := r.PathValue("id")
	events, changed, err := s.events.Read(id, after)
	if err != nil {
		writeError(w, requestID(r), 400, "invalid_cursor", "event cursor is invalid")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, requestID(r), 500, "stream_unavailable", "streaming is unavailable")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		for _, event := range events {
			data, _ := json.Marshal(event)
			if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", event.Sequence, event.Type, data); err != nil {
				return
			}
			after = event.Sequence
		}
		flusher.Flush()
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": heartbeat\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case <-changed:
			events, changed, err = s.events.Read(id, after)
			if err != nil {
				return
			}
		}
	}
}

func (s *Server) handleApproval(w http.ResponseWriter, r *http.Request) {
	if !requireRole(w, r, "approver") {
		return
	}
	key, ok := requireKey(w, r)
	if !ok {
		return
	}
	var input struct {
		Decision         string `json:"decision"`
		ExpectedRevision uint64 `json:"expected_revision"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	if input.Decision != "approve" && input.Decision != "deny" {
		writeError(w, requestID(r), 422, "invalid_decision", "decision must be approve or deny")
		return
	}
	id := r.PathValue("id")
	if _, err := domain.NewSessionID(id); err != nil {
		writeError(w, requestID(r), 400, "invalid_id", "invalid session ID")
		return
	}
	load := func() (domain.Session, bool) {
		session, err := s.loadSession(r.Context(), id)
		if err != nil {
			writeError(w, requestID(r), 404, "not_found", "session not found")
			return domain.Session{}, false
		}
		if session.Export().Owner != principal(r).ID && !principal(r).Can("admin") && !principal(r).Can("approver") {
			writeError(w, requestID(r), 403, "forbidden", "approval is not authorized")
			return domain.Session{}, false
		}
		return session, true
	}
	accepted := func(op string) {
		writeJSON(w, 202, map[string]any{"operation_id": op, "session_id": id, "status": "accepted"})
	}
	body, _ := json.Marshal(input)
	session, unlock, ok := s.lockForOperation(w, r, key, body, load, accepted)
	if !ok {
		return
	}
	defer unlock()
	if session.Export().Revision != input.ExpectedRevision {
		writeError(w, requestID(r), 409, "stale_revision", "session revision changed")
		return
	}
	pending := session.Pending()
	if len(pending) == 0 || string(pending[0].Call.ID) != r.PathValue("call_id") {
		writeError(w, requestID(r), 409, "invalid_state", "call is not pending")
		return
	}
	op, err := newID()
	if err != nil {
		writeError(w, requestID(r), 500, "internal_error", "unable to create operation")
		return
	}
	resource, duplicate, err := s.keys.Claim(principal(r).ID, key, r.Method, r.URL.Path, body, op)
	if errors.Is(err, errIdempotencyConflict) {
		writeError(w, requestID(r), 409, "idempotency_conflict", "key already used for another request")
		return
	}
	if err != nil {
		writeError(w, requestID(r), 500, "storage_error", "unable to save decision")
		return
	}
	if duplicate {
		accepted(resource)
		return
	}
	decision := domain.DecisionApprove
	if input.Decision == "deny" {
		decision = domain.DecisionDeny
	}
	ctx, cancel := context.WithCancel(s.root)
	s.registerOperation(id, cancel)
	if _, err := s.events.Append(id, resource, "approval.decision", correlated(map[string]any{"call_id": pending[0].Call.ID, "decision": input.Decision}, &session)); err != nil {
		cancel()
		s.finishOperation(id)
		writeError(w, requestID(r), 500, "storage_error", "unable to save decision event")
		return
	}
	if err := s.audit.Append(auditRecord{Principal: principal(r).ID, RequestID: requestID(r), Action: "approval.decision", Tool: string(pending[0].Call.Name), Decision: input.Decision, Status: "accepted", SessionID: id, CallID: string(pending[0].Call.ID), OperationID: resource}); err != nil {
		cancel()
		s.finishOperation(id)
		_, _ = s.events.Append(id, resource, "operation.failed", correlated(map[string]any{"code": "audit_unavailable"}, &session))
		writeError(w, requestID(r), 500, "storage_error", "unable to audit decision")
		return
	}
	if !s.startBackground(func() { s.runApproval(ctx, id, resource, principal(r).ID, requestID(r), pending[0].Call.ID, decision) }) {
		cancel()
		s.finishOperation(id)
		writeError(w, requestID(r), 503, "server_stopping", "server is stopping")
		return
	}
	accepted(resource)
}

func (s *Server) runApproval(ctx context.Context, id, op, actor, request string, call root.ToolCallID, decision domain.ToolDecision) {
	lock := s.sessionLock(id)
	lock.Lock()
	defer lock.Unlock()
	session, err := s.loadSession(context.WithoutCancel(ctx), id)
	if err != nil {
		s.finishWith(id, op, "operation.failed", map[string]string{"code": "storage_error"})
		return
	}
	if session.Status() == domain.StatusInterrupted && len(session.Pending()) > 0 {
		if err := session.ResumePending(); err != nil {
			s.finishWith(id, op, "operation.failed", correlated(map[string]any{"code": "operation_failed"}, &session))
			return
		}
	}
	session.SetServiceMetadata(session.Export().Owner, session.Export().Revision, op)
	batch := newEventBatcher(s, id, op, actor, request, &session)
	err = errors.Join(s.deps.Resolve.Execute(ctx, &session, call, decision, batch.Emit), batch.Flush())
	if capped, ok := application.IsContextCap(err); ok {
		// The answer to the call passed the cap, as a prompt's may. Until 25
		// December 2026 this was operation.failed, with the successor open,
		// idle and unnamed.
		s.continueCapped(capped, op, actor, request)
		s.finishOperation(id)
		return
	}
	s.journalSpentLimit(id, op, err, &session)
	s.endOperation(id, op, batch.ended, err, &session)
}

func (s *Server) handleCancel(w http.ResponseWriter, r *http.Request) {
	if !requireRole(w, r, "session_client") {
		return
	}
	var input struct {
		ExpectedRevision uint64 `json:"expected_revision"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	session, ok := s.ownedSession(w, r)
	if !ok {
		return
	}
	if session.Export().Revision != input.ExpectedRevision {
		writeError(w, requestID(r), 409, "stale_revision", "session revision changed")
		return
	}
	id := r.PathValue("id")
	if !s.cancelOperation(id) {
		lock := s.sessionLock(id)
		lock.Lock()
		defer lock.Unlock()
		// The turn may have completed after the first read. Never save that
		// stale snapshot over a newer transcript.
		session, ok = s.ownedSession(w, r)
		if !ok {
			return
		}
		if session.Export().Revision != input.ExpectedRevision {
			writeError(w, requestID(r), 409, "stale_revision", "session revision changed")
			return
		}
		if session.Status() != domain.StatusInterrupted && session.Status() != domain.StatusApproval && session.Status() != domain.StatusStreaming {
			writeError(w, requestID(r), 409, "invalid_state", "session has no active turn")
			return
		}
		// A turn that was interrupted has its end already. Without a call
		// left waiting there is nothing to cancel, and a client that cancels
		// twice is answered as before, without a second end in the journal
		// (until 25 December 2026 it got one).
		if session.Status() == domain.StatusInterrupted && len(session.Pending()) == 0 {
			writeJSON(w, 202, map[string]any{"session_id": id, "status": domain.StatusInterrupted})
			return
		}
		over, err := s.turnOver(id, session.Export().OperationID)
		if err != nil {
			writeError(w, requestID(r), 500, "storage_error", "unable to read events")
			return
		}
		if err := session.CancelPending(); err != nil || s.sessions.Save(r.Context(), session) != nil {
			writeError(w, requestID(r), 500, "storage_error", "unable to cancel turn")
			return
		}
		if over {
			writeJSON(w, 202, map[string]any{"session_id": id, "status": domain.StatusInterrupted})
			return
		}
		payload := correlated(map[string]any{"status": "interrupted"}, &session)
		if result := s.executionResult(session, ""); result != nil {
			payload["result"] = result
		}
		s.journal(id, session.Export().OperationID, "turn.interrupted", payload)
	}
	writeJSON(w, 202, map[string]any{"session_id": id, "status": "cancelling"})
}

// turnOver reports an operation whose turn ended, not one that waits for a
// decision.
func (s *Server) turnOver(id, op string) (bool, error) {
	history, _, err := s.events.Read(id, 0)
	if err != nil {
		return false, err
	}
	for _, event := range history {
		if event.OperationID == op && event.Type != "approval.required" && operationEnds[event.Type] {
			return true, nil
		}
	}
	return false, nil
}

// given reports a JSON field that was sent and is not null.
func given(raw json.RawMessage) bool {
	return len(raw) > 0 && !bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}
