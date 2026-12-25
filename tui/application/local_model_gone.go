package application

import (
	"fmt"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// LocalModelGoneError refuses the request of a session a local model served
// when settings.json no longer names that model. Every id that is not a
// local model goes to the remote provider, and on 25 December 2026 the whole
// transcript of such a session went with it.
type LocalModelGoneError struct{ Model root.ModelID }

func (e *LocalModelGoneError) Error() string {
	return fmt.Sprintf("%s served this session from local_models and settings.json no longer has it: nothing was sent to OpenRouter. Put the model back, or choose another one for the session with /model", e.Model)
}

// Lasting says that asking again fails the same way.
func (*LocalModelGoneError) Lasting() bool { return true }

// keepLocal remembers that a local model serves the session and refuses the
// request when it no longer does. A routed session chooses its models by its
// own rules.
func (u ContinueTurnUseCase) keepLocal(session *domain.Session, model root.ModelID) error {
	if u.LocalModel == nil {
		return nil
	}
	if _, routed := session.Routing(); routed {
		return nil
	}
	if u.LocalModel(model) {
		session.ServedLocally(model)
		return nil
	}
	if session.LocalModel() == model {
		return &LocalModelGoneError{Model: model}
	}
	return nil
}
