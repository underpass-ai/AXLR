package dto

// CompactedResult is one tool result a cut shortened.
type CompactedResult struct {
	Call string `json:"call_id"`
	Tool string `json:"tool"`
}
