package openai

import "encoding/json"

// toolDTO is a function tool: flat, not nested under "function" as in the
// chat completions shape. Strict is always sent, as false: the Responses API
// takes a tool that leaves it out as strict, and rewrites its schema so every
// optional argument is required. On 25 December 2026 gpt-6.2-sol could not
// search with axlr_tools for that reason: each call came with an invented
// name beside its query, and four of six runs ended in a tool loop.
type toolDTO struct {
	Type        string          `json:"type"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
	Strict      bool            `json:"strict"`
}
