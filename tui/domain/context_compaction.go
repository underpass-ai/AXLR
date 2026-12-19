package domain

// ContextCompaction is what one cut of a local model's request did, for
// the program that reads the run (--json's context.compacted line) and
// for the console's note to the model. A request that sends the session's
// last cut unchanged makes none.
type ContextCompaction struct {
	// Request is the session's request the cut applies to, counted from 1
	// as the receipt counts them; 0 when the session keeps no receipt.
	Request int
	// BytesBefore and BytesAfter are the request's messages as projected
	// and as cut; TokensBefore and TokensAfter the same in the model's
	// estimated tokens, against Cap.
	BytesBefore, BytesAfter        int
	TokensBefore, TokensAfter, Cap int
	// Shortened names the results the cut shortened, oldest first, at
	// most a bounded few; ShortenedCount counts them all.
	Shortened      []CompactedResult
	ShortenedCount int
	// CheckpointFrom and CheckpointUntil bound the transcript's messages
	// [from, until) one checkpoint replaced; both 0 without.
	CheckpointFrom, CheckpointUntil int
	// Folded is true when the oldest steps of the turn in progress folded
	// into one note.
	Folded bool
}
