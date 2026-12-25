package domain

import (
	"encoding/json"
	"path"

	axlr "github.com/underpass-ai/AXLR/domain"
)

// RefusedProposal is the content of the last write of the same path that
// was refused in the running turn, before the call id names, and never
// written: what that call's card compares it with. On 21 December 2026 a
// local_write refused for its missing mode came back with the mode and 164
// lines instead of 432, and the card of a new file showed nothing of it
// (issue #326). ok is false for another tool, without such a write, when a
// write of that path ran in between, and when the refused call had no
// content.
func (s SessionState) RefusedProposal(id axlr.ToolCallID) (content string, ok bool) {
	current := -1
	for i, record := range s.Activity {
		if record.Call.ID == id {
			current = i
		}
	}
	if current < 0 {
		return "", false
	}
	target, _, isWrite := writeProposal(s.Activity[current].Call)
	if !isWrite || target == "" {
		return "", false
	}
	running := map[axlr.ToolCallID]bool{}
	if start := lastTurnStart(s.Messages); start >= 0 {
		for _, message := range s.Messages[start:] {
			for _, call := range message.ToolCalls {
				running[call.ID] = true
			}
		}
	}
	for i := current - 1; i >= 0 && running[s.Activity[i].Call.ID]; i-- {
		record := s.Activity[i]
		if record.Outcome == nil {
			continue
		}
		proposed, text, isWrite := writeProposal(record.Call)
		if !isWrite || proposed != target {
			continue
		}
		if record.Decision != DecisionDeny || text == nil {
			return "", false
		}
		return *text, true
	}
	return "", false
}

// writeProposal reads a local_write's path and content, nil without one.
func writeProposal(call axlr.ToolCall) (target string, content *string, ok bool) {
	if call.Name != "local_write" {
		return "", nil, false
	}
	var arguments struct {
		Path    string  `json:"path"`
		Content *string `json:"content"`
	}
	if json.Unmarshal(call.Arguments.Bytes(), &arguments) != nil || arguments.Path == "" {
		return "", nil, false
	}
	return path.Clean(arguments.Path), arguments.Content, true
}
