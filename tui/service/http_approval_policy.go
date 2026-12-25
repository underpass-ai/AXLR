package service

import (
	"maps"
	"net/http"
	"slices"
	"strings"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// handleGetApprovalPolicy shows the policy in force, asked of the policy
// itself rather than read from the configuration. A tool has two answers:
// inside a session, where the loop reads the workspace without asking, and
// called directly.
func (s *Server) handleGetApprovalPolicy(w http.ResponseWriter, r *http.Request) {
	if !requireRole(w, r, "session_client") {
		return
	}
	mode := func(auto bool) domain.ApprovalMode {
		if auto {
			return domain.ApprovalAuto
		}
		return domain.ApprovalManual
	}
	var local, plugins []map[string]any
	for _, name := range slices.Sorted(maps.Keys(localToolEffects)) {
		identity, err := domain.NewLocalToolIdentity(strings.TrimPrefix(name, "local_"))
		if err != nil {
			writeError(w, requestID(r), 500, "internal_error", "unable to read approval policy")
			return
		}
		local = append(local, map[string]any{"tool": name,
			"session": mode(application.ApprovesInNormalMode(s.deps.Approval, identity, root.JSONValue{})),
			"direct":  mode(s.autoApproves(identity))})
	}
	for _, id := range s.Config.pluginIDs() {
		identity, err := domain.NewPluginToolIdentity(root.PluginRef{PluginID: root.PluginID(id), ToolName: "any"})
		if err != nil {
			writeError(w, requestID(r), 500, "internal_error", "unable to read approval policy")
			return
		}
		plugins = append(plugins, map[string]any{"plugin_id": id, "approval": mode(s.autoApproves(identity))})
	}
	writeJSON(w, 200, map[string]any{"local_tools": local, "plugins": plugins, "always_ask": domain.DestructiveRules()})
}

func (s *Server) autoApproves(id domain.ToolIdentity) bool {
	return s.deps.Approval != nil && s.deps.Approval.AutoApproves(id)
}

// directCallRuns reports a direct call that runs without an approver: its
// tool is auto and, as inside a session, its command is on no destructive
// rule.
func (s *Server) directCallRuns(id domain.ToolIdentity, arguments root.JSONValue) bool {
	if !s.autoApproves(id) {
		return false
	}
	session, err := domain.NewSession(domain.SessionID(strings.Repeat("0", 32)), domain.Workspace(s.Config.Workspace), "direct/call")
	return err == nil && application.DestructiveReason(s.deps.Approval, session, id, arguments) == ""
}

// recordAutomaticApproval audits and journals, before the call runs, that
// the policy approved it with nobody deciding. The loop's own reads are not
// here: no policy decides them, and their tool.completed says auto_approve.
func (s *Server) recordAutomaticApproval(id, op, actor, request string, call domain.PendingTool, session *domain.Session) error {
	if call.Decision != domain.DecisionAutoApprove || session == nil {
		return nil
	}
	tool, arguments, known, err := application.ResolveToolCall(session.ToolSnapshot(), call.Call)
	if err != nil || !known || application.ApprovesInNormalMode(nil, tool.Identity, arguments) {
		return nil
	}
	if err := s.audit.Append(auditRecord{Principal: actor, RequestID: request, Action: "approval.automatic", Tool: string(call.Call.Name), Decision: string(call.Decision), Status: "accepted", SessionID: id, CallID: string(call.Call.ID), OperationID: op}); err != nil {
		return err
	}
	_, err = s.events.Append(id, op, "approval.automatic", correlated(map[string]any{"call_id": call.Call.ID, "tool": call.Call.Name, "decision": call.Decision}, session))
	return err
}
