package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/adapters/storage"
	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// forgedToolsReady reports forged tools the service keeps; when it is false
// the error is already written.
func (s *Server) forgedToolsReady(w http.ResponseWriter, r *http.Request) bool {
	if !requireRole(w, r, "tool_operator") {
		return false
	}
	if !s.deps.ForgedTools.Enabled() {
		writeError(w, requestID(r), 409, "forged_tools_disabled", "forged and catalog tools are off in the service's settings")
		return false
	}
	return true
}

func (s *Server) handleListForgedTools(w http.ResponseWriter, r *http.Request) {
	if !s.forgedToolsReady(w, r) {
		return
	}
	registered, err := s.deps.ForgedTools.VerifiedTools(r.Context(), s.Config.Workspace)
	if err != nil {
		writeError(w, requestID(r), 500, "storage_error", "unable to read the forged tools")
		return
	}
	tools := make([]map[string]any, 0, len(registered))
	for _, tool := range registered {
		item := map[string]any{"name": tool.Name, "description": tool.Description, "schema": tool.InputSchema, "command": append([]string{tool.Program}, tool.Args...), "files": tool.Files, "forged_at": tool.ForgedAt}
		if tool.Session != "" {
			item["installed_by"] = tool.Session
		}
		if tool.Origin != nil {
			item["origin"] = tool.Origin
		}
		if tool.Broken != "" {
			item["broken"] = tool.Broken
		}
		tools = append(tools, item)
	}
	writeJSON(w, 200, map[string]any{"tools": tools, "forging": !s.Config.InstallOnly(storage.ExecSandboxSettings{Mode: s.deps.Sandbox.Mode})})
}

// handleListCatalogTools searches the signed indexes of the catalogs, read
// again when their cache is a day old.
func (s *Server) handleListCatalogTools(w http.ResponseWriter, r *http.Request) {
	if !s.forgedToolsReady(w, r) {
		return
	}
	limit := defaultSessionPage
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > maxSessionPage {
			writeError(w, requestID(r), 400, "invalid_limit", "limit must be 1 to "+strconv.Itoa(maxSessionPage))
			return
		}
		limit = parsed
	}
	matches, states, err := s.deps.ForgedTools.Search(r.Context(), s.Config.Workspace, strings.Fields(r.URL.Query().Get("query")))
	if err != nil {
		writeError(w, requestID(r), 503, "catalog_unavailable", "the catalogs cannot be read")
		return
	}
	tools := make([]map[string]any, 0, min(limit, len(matches)))
	for _, match := range matches[:min(limit, len(matches))] {
		entry := match.Tool
		item := map[string]any{"tool_id": match.Catalog + "/" + entry.Name, "version": entry.Version, "category": entry.Category, "tags": entry.Tags, "summary": entry.Summary, "program": entry.Program, "requires": entry.Requires, "network": entry.Network, "license": entry.License}
		if match.InstalledVersion != "" {
			item["installed_version"] = match.InstalledVersion
		}
		tools = append(tools, item)
	}
	catalogs := make([]map[string]any, 0, len(states))
	for _, state := range states {
		item := map[string]any{"name": state.Name, "readable": state.Index != nil}
		if state.Index != nil {
			item["generated_at"] = state.Index.GeneratedAt
		}
		if state.Warning != "" {
			item["warning"] = state.Warning
		}
		catalogs = append(catalogs, item)
	}
	writeJSON(w, 200, map[string]any{"tools": tools, "total": len(matches), "catalogs": catalogs})
}

// catalogInstall is what the approver of an install reads: the tool, the
// command it will run as and its files. The decision is about these digests.
type catalogInstall struct {
	application.ShownInstall
	Command  []string                    `json:"command"`
	Contents []application.ForgedFile    `json:"contents"`
	Requires application.CatalogRequires `json:"requires"`
	Network  bool                        `json:"network"`
	License  string                      `json:"license"`
	Warnings []string                    `json:"warnings,omitempty"`
}

// handleInstallCatalogTool fetches the tool, checks it against its catalog's
// signed index and leaves a call for an approver, which DecideToolCall
// decides. No policy approves it: an install brings a program in.
func (s *Server) handleInstallCatalogTool(w http.ResponseWriter, r *http.Request) {
	if !s.forgedToolsReady(w, r) {
		return
	}
	key, ok := requireKey(w, r)
	if !ok {
		return
	}
	var input struct {
		ToolID  string `json:"tool_id"`
		Version string `json:"version"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	catalog, name, named := strings.Cut(input.ToolID, "/")
	if !named || catalog == "" || name == "" || input.Version == "" {
		writeError(w, requestID(r), 422, "invalid_tool", "tool_id is catalog/name, as ListCatalogTools gives it, and version is required")
		return
	}
	body, _ := json.Marshal(input)
	if resource, duplicate, err := s.keys.Lookup(principal(r).ID, key, r.Method, r.URL.Path, body); err != nil {
		writeError(w, requestID(r), 409, "idempotency_conflict", "key already used for another request")
		return
	} else if duplicate {
		s.answerCall(w, resource)
		return
	}
	staged, err := s.deps.ForgedTools.Stage(r.Context(), s.Config.Workspace, application.InstallRequest{Name: name, Version: input.Version, Catalog: catalog})
	if err != nil {
		// The reason names the catalog, the tool or the digest that failed.
		writeError(w, requestID(r), 422, "invalid_tool", err.Error())
		return
	}
	shown := catalogInstall{ShownInstall: staged.Shown(), Command: append([]string{staged.Tool.Program}, staged.Tool.Args...), Contents: staged.Files, Requires: staged.Entry.Requires, Network: staged.Entry.Network, License: staged.Entry.License, Warnings: staged.Warnings}
	arguments, err := json.Marshal(map[string]string{"name": name, "version": staged.Entry.Version, "catalog": staged.Catalog})
	if err != nil {
		writeError(w, requestID(r), 500, "internal_error", "unable to create call")
		return
	}
	id, err := newID()
	if err != nil {
		writeError(w, requestID(r), 500, "internal_error", "unable to create call")
		return
	}
	resource, duplicate, err := s.keys.Claim(principal(r).ID, key, r.Method, r.URL.Path, body, id)
	if errors.Is(err, errIdempotencyConflict) {
		writeError(w, requestID(r), 409, "idempotency_conflict", "key already used for another request")
		return
	}
	if err != nil {
		writeError(w, requestID(r), 500, "storage_error", "unable to save call intent")
		return
	}
	if duplicate {
		s.answerCall(w, resource)
		return
	}
	call := toolCall{ID: resource, Owner: principal(r).ID, Tool: string(application.HostInstallToolName), Identity: application.InstallTool().Identity, Args: arguments, Install: &shown, Status: "pending_approval", Revision: 1}
	if err := s.audit.Append(auditRecord{Principal: principal(r).ID, RequestID: requestID(r), Action: "tool_call.create", Tool: call.Tool, Status: call.Status, CallID: call.ID}); err != nil {
		writeError(w, requestID(r), 500, "storage_error", "unable to audit call intent")
		return
	}
	if err := s.calls.Save(call); err != nil {
		writeError(w, requestID(r), 500, "storage_error", "unable to save call intent")
		return
	}
	writeJSON(w, 202, map[string]any{"call_id": resource, "status": call.shown(), "revision": call.Revision})
}

// answerCall answers a replayed key with its call as it stands.
func (s *Server) answerCall(w http.ResponseWriter, id string) {
	call, err := s.calls.Load(id)
	if err != nil {
		writeJSON(w, 202, map[string]any{"call_id": id, "status": "accepted"})
		return
	}
	writeJSON(w, 202, map[string]any{"call_id": id, "status": call.shown(), "revision": call.Revision})
}

// executeDirect runs an approved direct call: a tool, or the install of a
// catalog tool the approver was shown.
func (s *Server) executeDirect(ctx context.Context, call toolCall, arguments root.JSONValue) (domain.ToolOutcome, error) {
	if call.Install == nil {
		return s.deps.Tools.Execute(ctx, call.Identity, arguments)
	}
	tool, replaced, refused, err := s.deps.ForgedTools.InstallShown(ctx, s.Config.Workspace, call.Install.ShownInstall, call.Owner)
	if refused {
		return domain.ToolOutcome{Content: root.Text(err.Error()), IsError: true}, nil
	}
	if err != nil {
		return domain.ToolOutcome{}, err
	}
	files := make([]string, 0, len(tool.Files))
	for file := range tool.Files {
		files = append(files, application.ForgedToolsDir+"/"+tool.Name+"/"+file)
	}
	slices.Sort(files)
	content, err := json.Marshal(map[string]any{"installed": tool.Name, "version": call.Install.Version, "catalog": call.Install.Catalog, "replaced": replaced, "files": files})
	return domain.ToolOutcome{Content: root.Text(content)}, err
}
