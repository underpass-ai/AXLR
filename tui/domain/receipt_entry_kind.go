package domain

// ReceiptEntryKind names a line of a session's receipt journal: a model
// request or a tool call starting or ending, a Jev call ending, or a cut of
// the request about to start.
type ReceiptEntryKind string

const (
	ReceiptRequestStarted ReceiptEntryKind = "request.started"
	ReceiptRequestEnded   ReceiptEntryKind = "request.ended"
	ReceiptCallStarted    ReceiptEntryKind = "call.started"
	ReceiptCallEnded      ReceiptEntryKind = "call.ended"
	// ReceiptJudgementEnded is one call to Jev, the TypeSafe judge, with
	// how it ended and the cost its provider reported (issue #318).
	ReceiptJudgementEnded ReceiptEntryKind = "judgement.ended"
	// ReceiptContextCompacted: a local model's request about to start was
	// cut to fit its window (issue #311).
	ReceiptContextCompacted ReceiptEntryKind = "context.compacted"
)

// Validate refuses a kind the journal does not write.
func (k ReceiptEntryKind) Validate() error {
	switch k {
	case ReceiptRequestStarted, ReceiptRequestEnded, ReceiptCallStarted, ReceiptCallEnded, ReceiptJudgementEnded, ReceiptContextCompacted:
		return nil
	}
	return errReceiptEntryKind
}
