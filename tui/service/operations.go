package service

import (
	"encoding/json"
	"net/http"

	"github.com/underpass-ai/AXLR/tui/domain"
)

// operation is the shared, closed inventory for HTTP, gRPC and MCP. Local and
// plugin calls create the same durable approval intent as CreateToolCall.
type operation struct {
	Name, Tool, Description, Method, Path string
	Fields                                map[string]string
	Required                              []string
}

func operations() []operation {
	makeOp := func(name, tool, description, method, path string, required []string, fields map[string]string) operation {
		fields["idempotency_key"] = "string"
		fields["request_id"] = "string"
		return operation{name, "axlr_" + tool, description, method, path, fields, required}
	}
	return []operation{
		makeOp("Read", "read", "Request an approved local file read.", "POST", "/v1/tool-calls", []string{"arguments", "idempotency_key"}, map[string]string{"arguments": "object"}),
		makeOp("Write", "write", "Request an approved local file write.", "POST", "/v1/tool-calls", []string{"arguments", "idempotency_key"}, map[string]string{"arguments": "object"}),
		makeOp("Edit", "edit", "Request an approved local file edit.", "POST", "/v1/tool-calls", []string{"arguments", "idempotency_key"}, map[string]string{"arguments": "object"}),
		makeOp("Exec", "exec", "Request an approved local program execution.", "POST", "/v1/tool-calls", []string{"arguments", "idempotency_key"}, map[string]string{"arguments": "object"}),
		makeOp("ListPlugins", "list_plugins", "List exact registered external tool identities and schemas.", "GET", "/v1/tools", nil, map[string]string{}),
		makeOp("CallPlugin", "call_plugin", "Request one exact registered plugin/tool pair under approval policy.", "POST", "/v1/tool-calls", []string{"plugin_id", "tool_name", "arguments", "idempotency_key"}, map[string]string{"plugin_id": "string", "tool_name": "string", "arguments": "object"}),
		makeOp("CreateSession", "create_session", "Create a normal service session, optionally under an execution's policy, budget, sandbox, pinned skills, routing and correlation; the model may be left out with a routing, whose first candidate it takes.", "POST", "/v1/sessions", nil, map[string]string{"mode": "string", "model": "string", "policy": "object", "budget": "object", "sandbox": "object", "skills": "array", "routing": "object", "correlation": "object"}),
		makeOp("GetSession", "get_session", "Read an owned session, transcript and pending calls.", "GET", "/v1/sessions/{session_id}", []string{"session_id"}, map[string]string{"session_id": "string"}),
		makeOp("StartTurn", "start_turn", "Start a model turn with revision and idempotency guards.", "POST", "/v1/sessions/{session_id}/turns", []string{"session_id", "prompt", "expected_revision", "idempotency_key"}, map[string]string{"session_id": "string", "prompt": "string", "expected_revision": "integer"}),
		makeOp("StreamEvents", "stream_events", "Replay and briefly follow ordered session events; return a resume cursor. MCP progress notifications carry live events when a progress token is supplied.", "GET", "/v1/sessions/{session_id}/events", []string{"session_id"}, map[string]string{"session_id": "string", "after": "integer", "max_events": "integer", "wait_ms": "integer"}),
		makeOp("DecideSessionTool", "decide_session_tool", "Approve or deny one pending session call.", "POST", "/v1/sessions/{session_id}/approvals/{call_id}", []string{"session_id", "call_id", "decision", "expected_revision", "idempotency_key"}, map[string]string{"session_id": "string", "call_id": "string", "decision": "string", "expected_revision": "integer"}),
		makeOp("CancelSessionTurn", "cancel_session_turn", "Cancel a session turn without rolling back completed effects.", "POST", "/v1/sessions/{session_id}/cancel", []string{"session_id", "expected_revision"}, map[string]string{"session_id": "string", "expected_revision": "integer"}),
		makeOp("CloseSession", "close_session", "End a session's MADE instance; a later turn continues in its successor.", "POST", "/v1/sessions/{session_id}/close", []string{"session_id", "expected_revision"}, map[string]string{"session_id": "string", "expected_revision": "integer"}),
		makeOp("ListSessions", "list_sessions", "List your sessions, newest first, one page at a time.", "GET", "/v1/sessions", nil, map[string]string{"cursor": "string", "limit": "integer"}),
		makeOp("SetSessionTitle", "set_session_title", "Set a session's title; automatic titling never replaces it.", "PATCH", "/v1/sessions/{session_id}", []string{"session_id", "title", "expected_revision", "idempotency_key"}, map[string]string{"session_id": "string", "title": "string", "expected_revision": "integer"}),
		makeOp("ChangeSessionModel", "change_session_model", "Change the model of a session's next turns, between turns.", "POST", "/v1/sessions/{session_id}/model", []string{"session_id", "model", "expected_revision"}, map[string]string{"session_id": "string", "model": "string", "expected_revision": "integer"}),
		makeOp("SetSessionMode", "set_session_mode", "Set a session's work mode (normal, review, writer or research), between turns. A mode is a tool policy, not a sandbox.", "POST", "/v1/sessions/{session_id}/mode", []string{"session_id", "mode", "expected_revision"}, map[string]string{"session_id": "string", "mode": "string", "expected_revision": "integer"}),
		makeOp("GetLimits", "get_limits", "Read the limits a session runs under and its known cost.", "GET", "/v1/sessions/{session_id}/limits", []string{"session_id"}, map[string]string{"session_id": "string"}),
		makeOp("GrantSessionBudget", "grant_session_budget", "Allow a session more dollars than max_session_usd; needs the approver role.", "POST", "/v1/sessions/{session_id}/budget-grants", []string{"session_id", "usd", "idempotency_key"}, map[string]string{"session_id": "string", "usd": "number"}),
		makeOp("StartCeremony", "start_ceremony", "Start a debug or delivery ceremony with its brief.", "POST", "/v1/sessions/{session_id}/ceremony", []string{"session_id", "kind", "brief", "expected_revision", "idempotency_key"}, map[string]string{"session_id": "string", "kind": "string", "brief": "string", "expected_revision": "integer"}),
		makeOp("GetCeremony", "get_ceremony", "Read a session's ceremony: its step, state and receipts.", "GET", "/v1/sessions/{session_id}/ceremony", []string{"session_id"}, map[string]string{"session_id": "string"}),
		makeOp("GetApprovalPolicy", "get_approval_policy", "Read which tools run without an approver.", "GET", "/v1/approval-policy", nil, map[string]string{}),
		makeOp("ListServers", "list_servers", "List the registered MCP servers and whether each answers.", "GET", "/v1/servers", nil, map[string]string{}),
		makeOp("ListForgedTools", "list_forged_tools", "List the workspace's forged and installed tools and whether their files are intact.", "GET", "/v1/forged-tools", nil, map[string]string{}),
		makeOp("ListCatalogTools", "list_catalog_tools", "Search the signed catalogs of tools.", "GET", "/v1/catalog-tools", nil, map[string]string{"query": "string", "limit": "integer"}),
		makeOp("InstallCatalogTool", "install_catalog_tool", "Ask to install a catalog tool; an approver decides it with DecideToolCall.", "POST", "/v1/catalog-installs", []string{"tool_id", "version", "idempotency_key"}, map[string]string{"tool_id": "string", "version": "string"}),
		makeOp("ListTools", "list_tools", "List local and registered MCP tools, optionally filtered by origin.", "GET", "/v1/tools", nil, map[string]string{"origin": "string"}),
		makeOp("CreateToolCall", "create_tool_call", "Create a durable call intent subject to approval policy.", "POST", "/v1/tool-calls", []string{"tool", "arguments", "idempotency_key"}, map[string]string{"tool": "string", "arguments": "object"}),
		makeOp("GetToolCall", "get_tool_call", "Read a direct call's status and result.", "GET", "/v1/tool-calls/{call_id}", []string{"call_id"}, map[string]string{"call_id": "string"}),
		makeOp("DecideToolCall", "decide_tool_call", "Approve or deny one durable direct call.", "POST", "/v1/tool-calls/{call_id}/decisions", []string{"call_id", "decision", "expected_revision", "idempotency_key"}, map[string]string{"call_id": "string", "decision": "string", "expected_revision": "integer"}),
		makeOp("Liveness", "liveness", "Read service liveness after client authentication.", "GET", "/livez", nil, map[string]string{}),
		makeOp("Readiness", "readiness", "Check model configuration and required engine discovery.", "GET", "/readyz", nil, map[string]string{}),
	}
}

func (op operation) schema() map[string]any {
	properties := map[string]any{}
	for name, kind := range op.Fields {
		field := map[string]any{"type": kind}
		if kind == "integer" {
			field["minimum"] = 0
			field["maximum"] = ^uint64(0)
		}
		if name == "wait_ms" {
			field["maximum"] = 30000
		}
		if name == "max_events" {
			field["minimum"], field["maximum"] = 1, 256
		}
		if name == "limit" {
			field["minimum"], field["maximum"] = 1, maxSessionPage
		}
		if name == "usd" {
			field["exclusiveMinimum"], field["maximum"] = 0, domain.MaxBudgetGrantUSD
		}
		if name == "idempotency_key" {
			field["pattern"] = keyPattern.String()
		}
		properties[name] = field
	}
	required := op.Required
	if required == nil {
		required = []string{}
	}
	return map[string]any{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
}

// operationResult retains exact JSON numbers across protobuf and MCP. Errors
// carry the existing service error envelope rather than a second vocabulary.
type operationResult struct {
	StatusCode int             `json:"status_code"`
	RequestID  string          `json:"request_id"`
	Body       json.RawMessage `json:"body"`
}

func resultError(code int, request, kind, message string) operationResult {
	body, _ := json.Marshal(map[string]any{"error": map[string]string{"code": kind, "message": message, "request_id": request}})
	return operationResult{code, request, body}
}

// inventory is the shared read-only copy that every request consults.
var inventory = operations()

func findOperation(name string) (operation, bool) {
	for _, op := range inventory {
		if op.Name == name {
			return op, true
		}
	}
	return operation{}, false
}

type responseBuffer struct {
	header http.Header
	status int
	body   []byte
}

func (w *responseBuffer) Header() http.Header { return w.header }
func (w *responseBuffer) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
}
func (w *responseBuffer) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	w.body = append(w.body, data...)
	return len(data), nil
}
