package domain

import axlr "github.com/underpass-ai/AXLR/domain"

// CompactedResult is one tool result a cut shortened: its call and tool.
type CompactedResult struct {
	Call axlr.ToolCallID
	Tool axlr.ToolName
}
