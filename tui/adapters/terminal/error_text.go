package terminal

import (
	"errors"

	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// ErrorText is an error in the console's language when it is one a person
// causes, and its own text otherwise: on 25 December 2026 a Spanish console
// answered /export, /memory and /tools in English.
func (t Theme) ErrorText(err error) string {
	var worded *application.WordedError
	var gone *application.LocalModelGoneError
	switch {
	case errors.As(err, &gone):
		return t.Tf("error.localModelGone", gone.Model)
	case errors.As(err, &worded):
		return t.Tf("error."+worded.Label, worded.Args...)
	case errors.Is(err, domain.ErrSessionID):
		return t.T("error.sessionID")
	}
	return err.Error()
}
