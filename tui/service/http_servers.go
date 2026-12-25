package service

import (
	"context"
	"net/http"
	"slices"

	"github.com/underpass-ai/AXLR/tui/domain"
)

// ServerListPort asks every registered MCP server for its tools now.
type ServerListPort interface {
	List(context.Context) ([]domain.PluginState, error)
}

// handleListServers shows the MCP servers and whether each answers. It names
// no address and none of a server's own error text, either of which may
// carry a credential.
func (s *Server) handleListServers(w http.ResponseWriter, r *http.Request) {
	if !requireRole(w, r, "session_client") {
		return
	}
	if s.deps.Servers == nil {
		writeError(w, requestID(r), 503, "engine_unavailable", "the MCP servers cannot be listed")
		return
	}
	states, err := s.deps.Servers.List(r.Context())
	if err != nil {
		writeError(w, requestID(r), 503, "engine_unavailable", "the MCP servers cannot be listed")
		return
	}
	servers := make([]map[string]any, 0, len(states))
	for _, state := range states {
		name := state.Profile.ID.String()
		connection := "connected"
		if state.Error != "" {
			connection = "unavailable"
		}
		servers = append(servers, map[string]any{"name": name, "required": slices.Contains(engineIDs, name), "approval": state.Profile.Approval, "state": connection, "tools": len(state.Tools)})
	}
	writeJSON(w, 200, map[string]any{"servers": servers})
}
