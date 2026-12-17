package localmodels

import (
	"context"

	root "github.com/underpass-ai/AXLR/domain"
)

// Unavailable is a configured model that cannot be reached, its key not
// set: every request gets Err, which names what to set.
type Unavailable struct{ Err error }

func (u Unavailable) Complete(context.Context, root.CompletionRequest) (root.CompletionResult, error) {
	return root.CompletionResult{}, u.Err
}

func (u Unavailable) Stream(context.Context, root.CompletionRequest, func(root.Text) error) (root.CompletionResult, error) {
	return root.CompletionResult{}, u.Err
}
