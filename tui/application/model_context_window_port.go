package application

import (
	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// ModelContextWindowPort reports what the console knows about a model's
// context. ContextWindow is the window, in tokens, it must respect: the
// configured window of a local model, capped by the settings' global limit;
// zero means unknown. ContextBudget is the byte budget of the projection:
// derived from the window of a local model, and from the settings' prompt
// budget for a remote one, whose every prompt token is paid for.
type ModelContextWindowPort interface {
	ContextWindow(root.ModelID) domain.ContextWindow
	ContextBudget(root.ModelID) domain.ContextBudget
}

// ServedWindowPort learns the window a local model's server serves from its
// refusal of a longer request, so the launch's later requests are sized to
// it rather than refused first. A ModelContextWindowPort may implement it.
type ServedWindowPort interface {
	ObserveServedWindow(root.ModelID, int)
	// ServedContextCap is the cap, in tokens, of a request's whole context
	// in a window of that size: what is left after the model's reserve for
	// the reply.
	ServedContextCap(root.ModelID, int) int
}

// sessionModel is the model a session's requests go to: a ceremony may ask
// another model than the session's, such as the planner.
func sessionModel(s domain.Session) root.ModelID {
	model := s.Export().Model
	if run, live := s.Ceremony(); live && run.Model != "" {
		model = root.ModelID(run.Model)
	}
	return model
}

// projectionBudget is the byte budget the default projection applies to a
// session's requests: the session model's, the default prompt budget when
// nothing is known about the model, and within the compact budget while a
// compact ceremony step is running.
func projectionBudget(windows ModelContextWindowPort, s domain.Session) domain.ContextBudget {
	// Without Windows nothing is known about the model, and an unknown
	// window gets the prompt budget, never the ceiling.
	budget := domain.ContextBudgetForWindow(0)
	if windows != nil {
		budget = windows.ContextBudget(sessionModel(s))
	}
	if _, _, compact := compactRun(s); compact {
		budget = budget.Smaller(domain.CompactContextBudget())
	}
	return budget
}
