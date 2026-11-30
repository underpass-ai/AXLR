package application

type ReviewRequest struct {
	// SessionModel is the reviewer's model unless reviewer_model is set.
	SessionModel string
	Rubric       string
	Draft        string
	// ReturnReason is the person's reason when the draft came back to review.
	ReturnReason string
	// Stream, when set, is the session's request path the reviewer's
	// requests take (budget, routing, ledger, receipt); nil streams
	// directly, outside an execution.
	Stream ModelStreamPort
}
