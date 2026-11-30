package application

// RecallRequest is one read of memory under an about: a wake (with an
// intent the store may focus on), a question, or a span of history (Since
// onwards, else the newest Entries).
type RecallRequest struct {
	Mode, About, Intent, Since string
	Entries                    int
	// Continuation reads the next page of a history: the token an
	// earlier history answer gave, with the same about and since.
	Continuation string
}
