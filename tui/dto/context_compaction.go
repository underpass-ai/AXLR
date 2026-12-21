package dto

// ContextCompaction is the runtime contract's report of one cut of a local
// model's request to fit its window (docs/runtime-contract.md, Events):
// the payload of `axlr-tui --exec --json`'s context.compacted line.
type ContextCompaction struct {
	// Request is the session's request it applies to, as the receipt's
	// requests[].index counts them; absent without a receipt.
	Request      int `json:"request,omitempty"`
	BytesBefore  int `json:"bytes_before"`
	BytesAfter   int `json:"bytes_after"`
	TokensBefore int `json:"tokens_before"`
	TokensAfter  int `json:"tokens_after"`
	CapTokens    int `json:"cap_tokens"`
	// Shortened names at most 20 of the results the cut shortened, oldest
	// first; ShortenedCount counts them all.
	Shortened      []CompactedResult `json:"shortened"`
	ShortenedCount int               `json:"shortened_count"`
	// Checkpoint is the transcript's range one checkpoint replaced;
	// absent without one.
	Checkpoint *CompactionCheckpoint `json:"checkpoint,omitempty"`
	Folded     bool                  `json:"folded,omitempty"`
}
