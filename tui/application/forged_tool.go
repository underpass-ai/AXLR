package application

import "encoding/json"

// ForgedTool is one registered tool of a workspace: what the model sees, the
// command the console runs from the workspace root with the arguments as JSON
// on stdin, and the SHA-256 of each file it was forged with.
type ForgedTool struct {
	Name        string            `json:"name"`
	Description string            `json:"description"`
	InputSchema json.RawMessage   `json:"input_schema"`
	Program     string            `json:"program"`
	Args        []string          `json:"args"`
	Files       map[string]string `json:"files"`
	ForgedAt    string            `json:"forged_at,omitempty"`
	Session     string            `json:"session,omitempty"`
	// TimeoutMS is how long axlr_run_tool lets the tool run, in milliseconds;
	// 0 keeps the runtime's default. axlr_forge_tool stores it with the tool.
	TimeoutMS int64 `json:"timeout_ms,omitempty"`
	// Broken is why axlr_tools found the tool's files changed or missing; it
	// is set only in the listing, never stored.
	Broken string `json:"-"`
	// Origin names the catalog a tool was installed from; nil for a tool
	// the model forged. An older console refuses a registry that carries
	// it, since it reads the registry strictly.
	Origin *ToolOrigin `json:"origin,omitempty"`
}

// ToolOrigin is where an installed tool came from: the catalog, the
// version installed and the generated_at of the signed index that
// carried its digests.
type ToolOrigin struct {
	Catalog          string `json:"catalog"`
	Version          string `json:"version"`
	IndexGeneratedAt string `json:"index_generated_at,omitempty"`
}
