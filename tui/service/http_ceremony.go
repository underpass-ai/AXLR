package service

import (
	"encoding/json"
	"errors"
	"net/http"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// handleStartCeremony starts a debug or delivery ceremony with the turn that
// carries its brief, as the console's /debug and /delivery do. Repair and
// improve need clones and git credentials the service has not.
func (s *Server) handleStartCeremony(w http.ResponseWriter, r *http.Request) {
	if !requireRole(w, r, "session_client") {
		return
	}
	key, ok := requireKey(w, r)
	if !ok {
		return
	}
	var input struct {
		Kind             string `json:"kind"`
		Brief            string `json:"brief"`
		ExpectedRevision uint64 `json:"expected_revision"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	kind := domain.WorkMode(input.Kind)
	if kind != domain.ModeDebug && kind != domain.ModeDelivery {
		writeError(w, requestID(r), 422, "invalid_kind", "kind must be debug or delivery")
		return
	}
	brief, err := root.NewText(input.Brief)
	if err != nil || brief == "" {
		writeError(w, requestID(r), 422, "invalid_brief", "brief is required")
		return
	}
	body, _ := json.Marshal(input)
	s.startTurn(w, r, turnRequest{key: key, body: body, prompt: brief, revision: input.ExpectedRevision, ceremony: kind})
}

// ceremonyStarts reports a session whose ceremony can begin; when it is
// false the error is already written. The definition is checked here, before
// the operation is accepted, so the caller reads why it is refused.
func (s *Server) ceremonyStarts(w http.ResponseWriter, r *http.Request, session domain.Session, kind domain.WorkMode) bool {
	if run, live := session.Ceremony(); live {
		writeError(w, requestID(r), 409, "ceremony_running", "the session already runs "+run.Definition)
		return false
	}
	if err := application.CeremonyPermitted(session); err != nil {
		writeError(w, requestID(r), 409, "invalid_state", err.Error())
		return false
	}
	definition, err := s.deps.Start.Continue.Ceremonies.Prepared(r.Context(), kind)
	switch {
	case err == nil:
		return true
	case errors.Is(err, application.ErrCeremonyNotPrepared):
		writeError(w, requestID(r), 409, "ceremony_not_prepared", definition.Name+" "+definition.Version+" is not published in MADE; its operator publishes it")
	case errors.Is(err, application.ErrCeremonyDefinitionDiffers):
		writeError(w, requestID(r), 409, "ceremony_definition_differs", "the "+definition.Name+" "+definition.Version+" published in MADE is not the one AXLR ships")
	default:
		writeError(w, requestID(r), 503, "engine_unavailable", "MADE did not answer")
	}
	return false
}

func (s *Server) handleGetCeremony(w http.ResponseWriter, r *http.Request) {
	if !requireRole(w, r, "session_client") {
		return
	}
	session, ok := s.ownedSession(w, r)
	if !ok {
		return
	}
	events, _, err := s.events.Read(string(session.ID()), 0)
	if err != nil {
		writeError(w, requestID(r), 500, "storage_error", "unable to read events")
		return
	}
	view, found := readCeremony(events, session)
	if !found {
		writeError(w, requestID(r), 404, "not_found", "the session has run no ceremony")
		return
	}
	writeJSON(w, 200, view)
}
