package domain

// ReceiptEntryKind names a line of a session's receipt journal: a model
// request or a tool call starting or ending, or a Jev call ending.
type ReceiptEntryKind string

const (
	ReceiptRequestStarted ReceiptEntryKind = "request.started"
	ReceiptRequestEnded   ReceiptEntryKind = "request.ended"
	ReceiptCallStarted    ReceiptEntryKind = "call.started"
	ReceiptCallEnded      ReceiptEntryKind = "call.ended"
	// ReceiptJudgementEnded is one call to Jev, the TypeSafe judge, with
	// how it ended and the cost its provider reported (issue #318).
	ReceiptJudgementEnded ReceiptEntryKind = "judgement.ended"
)

// Validate refuses a kind the journal does not write.
func (k ReceiptEntryKind) Validate() error {
	switch k {
	case ReceiptRequestStarted, ReceiptRequestEnded, ReceiptCallStarted, ReceiptCallEnded, ReceiptJudgementEnded:
		return nil
	}
	return errReceiptEntryKind
}
