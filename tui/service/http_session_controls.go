package service

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
)

const (
	defaultSessionPage = 50
	maxSessionPage     = 200
)

// handleListSessions lists the caller's sessions, or everyone's for an
// admin, newest first.
func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	if !requireRole(w, r, "session_client") {
		return
	}
	query := application.ListSessionsQuery{Owner: principal(r).ID, Everyone: principal(r).Can("admin"), Limit: defaultSessionPage}
	if raw := r.URL.Query().Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > maxSessionPage {
			writeError(w, requestID(r), 400, "invalid_limit", fmt.Sprintf("limit must be 1 to %d", maxSessionPage))
			return
		}
		query.Limit = limit
	}
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		after, err := parseSessionCursor(raw)
		if err != nil {
			writeError(w, requestID(r), 400, "invalid_cursor", "cursor must be a next_cursor of this list")
			return
		}
		query.After = after
	}
	page, err := (application.ListSessionsUseCase{Sessions: s.sessions, Labels: s.deps.Labels}).Execute(r.Context(), query)
	if err != nil {
		writeError(w, requestID(r), 500, "storage_error", "unable to list sessions")
		return
	}
	sessions := make([]map[string]any, 0, len(page.Sessions))
	for _, session := range page.Sessions {
		sessions = append(sessions, map[string]any{"id": session.ID, "title": session.Title, "model": session.Model, "status": session.Status, "revision": session.Revision, "updated_at": session.UpdatedAt.UTC()})
	}
	var next any
	if !page.Next.IsZero() {
		next = formatSessionCursor(page.Next)
	}
	writeJSON(w, 200, map[string]any{"sessions": sessions, "next_cursor": next})
}

// formatSessionCursor makes a place in the list opaque: clients pass it back
// and read nothing in it.
func formatSessionCursor(c domain.SessionCursor) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(c.UpdatedAt.UnixNano(), 10) + "." + string(c.ID)))
}

func parseSessionCursor(raw string) (domain.SessionCursor, error) {
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return domain.SessionCursor{}, err
	}
	at, id, ok := strings.Cut(string(data), ".")
	if !ok {
		return domain.SessionCursor{}, errors.New("cursor names no session")
	}
	nanos, err := strconv.ParseInt(at, 10, 64)
	if err != nil {
		return domain.SessionCursor{}, err
	}
	session, err := domain.NewSessionID(id)
	if err != nil {
		return domain.SessionCursor{}, err
	}
	return domain.SessionCursor{UpdatedAt: time.Unix(0, nanos), ID: session}, nil
}

// handleSetSessionTitle sets the title a session is listed by. The title is
// a label beside the transcript, so it can change while a turn runs and it
// leaves the revision as it was.
func (s *Server) handleSetSessionTitle(w http.ResponseWriter, r *http.Request) {
	if !requireRole(w, r, "session_client") {
		return
	}
	key, ok := requireKey(w, r)
	if !ok {
		return
	}
	var input struct {
		Title            string `json:"title"`
		ExpectedRevision uint64 `json:"expected_revision"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	title, err := domain.NewSessionTitle(input.Title)
	if err != nil {
		writeError(w, requestID(r), 422, "invalid_title", err.Error())
		return
	}
	session, ok := s.ownedSession(w, r)
	if !ok {
		return
	}
	id := string(session.ID())
	body := fmt.Appendf(nil, "%d\x00%s", input.ExpectedRevision, title)
	s.titles.Lock()
	defer s.titles.Unlock()
	answer := func(session domain.Session) {
		writeJSON(w, 200, map[string]any{"session_id": id, "title": s.sessionTitle(r.Context(), session), "revision": session.Export().Revision})
	}
	if _, duplicate, err := s.keys.Lookup(principal(r).ID, key, r.Method, r.URL.Path, body); errors.Is(err, errIdempotencyConflict) {
		writeError(w, requestID(r), 409, "idempotency_conflict", "key already used for another request")
		return
	} else if err != nil {
		writeError(w, requestID(r), 500, "storage_error", "unable to read title intent")
		return
	} else if duplicate {
		// A replay answers with the title as it stands, never undoing a
		// later one.
		answer(session)
		return
	}
	if session.Export().Revision != input.ExpectedRevision {
		writeError(w, requestID(r), 409, "stale_revision", "session revision changed")
		return
	}
	// The key is claimed once the title is saved: a crash in between leaves
	// the retry to save the same title again, never a claim without it.
	if err := (application.SetSessionTitleUseCase{Labels: s.deps.Labels}).Execute(r.Context(), session.ID(), title); err != nil {
		writeError(w, requestID(r), 500, "storage_error", "unable to save title")
		return
	}
	if _, _, err := s.keys.Claim(principal(r).ID, key, r.Method, r.URL.Path, body, id); err != nil {
		writeError(w, requestID(r), 500, "storage_error", "unable to save title intent")
		return
	}
	answer(session)
}

// sessionTitle is the title ListSessions gives a session, best effort.
func (s *Server) sessionTitle(ctx context.Context, session domain.Session) root.Text {
	labels, _ := s.deps.Labels.Load(ctx)
	first := ""
	for _, message := range session.Messages() {
		if message.Role == root.RoleUser {
			first = application.PersonTyped(string(message.Content))
			break
		}
	}
	return application.ListedTitle(labels[session.ID()], first)
}

// lockBetweenTurns holds an owned session that no turn is using, at the
// revision the caller read. A running turn keeps the session's lock to its
// end, so waiting for it would answer minutes later: it is refused at once.
// When ok is false the error is already written and unlock is nil.
func (s *Server) lockBetweenTurns(w http.ResponseWriter, r *http.Request, revision uint64) (domain.Session, func(), bool) {
	// Ownership first: a stranger does not learn whether a turn runs.
	if _, ok := s.ownedSession(w, r); !ok {
		return domain.Session{}, nil, false
	}
	unlock, err := s.lockIdleSession(r.Context(), r.PathValue("id"))
	if errors.Is(err, errOperationInProgress) {
		writeError(w, requestID(r), 409, "operation_in_progress", "session has a running turn; cancel it first")
		return domain.Session{}, nil, false
	}
	if err != nil {
		writeError(w, requestID(r), 503, "server_stopping", "request cancelled")
		return domain.Session{}, nil, false
	}
	session, ok := s.ownedSession(w, r)
	if !ok {
		unlock()
		return domain.Session{}, nil, false
	}
	if session.Export().Revision != revision {
		unlock()
		writeError(w, requestID(r), 409, "stale_revision", "session revision changed")
		return domain.Session{}, nil, false
	}
	return session, unlock, true
}

// lockForOperation holds a session for a request that starts an operation on
// it. The request's key is looked up before the lock and again once the
// session is known to be busy or free: until 25 December 2026 a retry of the
// request that started a turn waited for the lock that turn holds, 52 seconds
// of it, to be told that it was accepted. load answers the caller's own
// errors, replay a key already claimed. When ok is false the answer is
// already written and unlock is nil.
func (s *Server) lockForOperation(w http.ResponseWriter, r *http.Request, key string, body []byte, load func() (domain.Session, bool), replay func(resource string)) (domain.Session, func(), bool) {
	replayed := func() bool {
		resource, duplicate, err := s.keys.Lookup(principal(r).ID, key, r.Method, r.URL.Path, body)
		if err != nil {
			writeError(w, requestID(r), 409, "idempotency_conflict", "key already used for another request")
		} else if duplicate {
			replay(resource)
		}
		return err != nil || duplicate
	}
	if _, ok := load(); !ok || replayed() {
		return domain.Session{}, nil, false
	}
	unlock, err := s.lockIdleSession(r.Context(), r.PathValue("id"))
	if errors.Is(err, errOperationInProgress) {
		// The operation may be this very request's, claimed since.
		if !replayed() {
			writeError(w, requestID(r), 409, "operation_in_progress", "session already has an operation")
		}
		return domain.Session{}, nil, false
	}
	if err != nil {
		writeError(w, requestID(r), 503, "server_stopping", "request cancelled")
		return domain.Session{}, nil, false
	}
	if replayed() {
		unlock()
		return domain.Session{}, nil, false
	}
	session, ok := load()
	if !ok {
		unlock()
		return domain.Session{}, nil, false
	}
	return session, unlock, true
}

var errOperationInProgress = errors.New("the session has an operation")

// lockIdleSession takes the lock of a session without an operation. It waits
// for the requests that hold it briefly, never for a turn, which holds it to
// its end.
func (s *Server) lockIdleSession(ctx context.Context, id string) (func(), error) {
	lock := s.sessionLock(id)
	for !lock.TryLock() {
		if s.operating(id) {
			return nil, errOperationInProgress
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
	if s.operating(id) {
		// Accepted, its turn not begun yet.
		lock.Unlock()
		return nil, errOperationInProgress
	}
	return lock.Unlock, nil
}

// operating reports a session with an accepted operation.
func (s *Server) operating(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, active := s.operations[id]
	return active
}

// handleChangeSessionModel changes the model of the session's next turns,
// as the console's /model does.
func (s *Server) handleChangeSessionModel(w http.ResponseWriter, r *http.Request) {
	if !requireRole(w, r, "session_client") {
		return
	}
	var input struct {
		Model            string `json:"model"`
		ExpectedRevision uint64 `json:"expected_revision"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	model, err := root.NewModelID(input.Model)
	if err != nil {
		writeError(w, requestID(r), 422, "invalid_model", "invalid model")
		return
	}
	if !s.Config.AllowsModel(model) {
		writeError(w, requestID(r), 422, "invalid_model", modelNotAllowed(model))
		return
	}
	session, unlock, ok := s.lockBetweenTurns(w, r, input.ExpectedRevision)
	if !ok {
		return
	}
	defer unlock()
	if _, routed := session.Routing(); routed {
		// The routing picks each request's model: the change would do
		// nothing.
		writeError(w, requestID(r), 409, "invalid_state", "the session's routing chooses its models")
		return
	}
	if !changeable(session) {
		writeError(w, requestID(r), 409, "invalid_state", "decide or cancel the session's turn before changing its model")
		return
	}
	if err := (application.ChangeSessionModelUseCase{Store: s.sessions}).Execute(r.Context(), &session, model); err != nil {
		writeError(w, requestID(r), 500, "storage_error", "unable to change model")
		return
	}
	writeJSON(w, 200, map[string]any{"model": model, "revision": input.ExpectedRevision + 1})
}

// handleSetSessionMode sets the work mode of the session's next turns.
func (s *Server) handleSetSessionMode(w http.ResponseWriter, r *http.Request) {
	if !requireRole(w, r, "session_client") {
		return
	}
	var input struct {
		Mode             string `json:"mode"`
		ExpectedRevision uint64 `json:"expected_revision"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	mode, err := policyMode(input.Mode)
	if err != nil {
		writeError(w, requestID(r), 422, "invalid_mode", err.Error())
		return
	}
	session, unlock, ok := s.lockBetweenTurns(w, r, input.ExpectedRevision)
	if !ok {
		return
	}
	defer unlock()
	if !changeable(session) {
		writeError(w, requestID(r), 409, "invalid_state", "decide or cancel the session's turn before changing its mode")
		return
	}
	if run, live := session.Ceremony(); live {
		// Its steps would go on under a mode that is not theirs.
		writeError(w, requestID(r), 409, "ceremony_running", "the session runs "+run.Definition+"; it returns to normal mode when it ends")
		return
	}
	if err := (application.SetSessionModeUseCase{Store: s.sessions}).Execute(r.Context(), &session, mode); err != nil {
		writeError(w, requestID(r), 500, "storage_error", "unable to change mode")
		return
	}
	writeJSON(w, 200, map[string]any{"mode": mode, "revision": input.ExpectedRevision + 1})
}

// changeable reports a session between turns, with no call waiting.
func changeable(session domain.Session) bool {
	switch session.Status() {
	case domain.StatusIdle, domain.StatusComplete, domain.StatusInterrupted:
		return len(session.Pending()) == 0
	}
	return false
}

// policyMode reads a mode a client may set: the four that are only a tool
// policy. The others start a ceremony.
func policyMode(raw string) (domain.WorkMode, error) {
	mode := domain.WorkMode(raw)
	if !mode.IsPolicy() {
		return "", errors.New("mode must be normal, review, writer or research")
	}
	return mode, nil
}

// deniedModel is the first model the session's requests could go to that
// allowed_models leaves out: its own, or a candidate of its routing.
func (s *Server) deniedModel(session domain.Session) root.ModelID {
	models := []root.ModelID{session.Export().Model}
	if routing, routed := session.Routing(); routed {
		models = routing.Candidates()
	}
	for _, model := range models {
		if !s.Config.AllowsModel(model) {
			return model
		}
	}
	return ""
}

func modelNotAllowed(model root.ModelID) string {
	return "model " + string(model) + " is not in the service's allowed_models"
}
