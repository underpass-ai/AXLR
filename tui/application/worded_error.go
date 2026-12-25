package application

// WordedError is an error a person causes and reads: the console says it in
// their language by Label ("error.<Label>" in its texts, given Args), and
// every other reader gets Text.
type WordedError struct {
	Label string
	Args  []any
	Text  string
}

func (e *WordedError) Error() string { return e.Text }

// errNothingToExport refuses /export and /session export of a session
// without messages.
var errNothingToExport = &WordedError{Label: "nothingToExport", Text: "the session has nothing to export yet"}
