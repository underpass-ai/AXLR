package application

import (
	"context"
	"testing"

	"github.com/underpass-ai/AXLR/adapters/provider"
	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// Issue #288: the session itself keeps a lasting provider refusal, so a
// reader without the error (GetSession) says failed too; a refusal that
// passes by itself stays interrupted, and the next turn starts clean.
func TestTheSessionKeepsALastingProviderFailure(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want domain.ExecutionStatus
	}{
		"bad key":      {&provider.ProviderError{StatusCode: 401, Category: provider.CategoryAuthentication, Message: "User not found."}, domain.ExecutionFailed},
		"rate limited": {&provider.ProviderError{StatusCode: 429, Category: provider.CategoryRateLimited}, domain.ExecutionInterrupted},
	} {
		t.Run(name, func(t *testing.T) {
			u := agentWith(nil, func(context.Context, root.CompletionRequest, func(root.Text) error) (root.CompletionResult, error) {
				return root.CompletionResult{}, tc.err
			})
			u.Continue.ModelRetryWaits = quickRetries
			s := turnSession(t)
			if err := s.BeginTurn("Say only: ok", turnTools()); err != nil {
				t.Fatal(err)
			}
			if err := u.Execute(context.Background(), &s, ignoreEvent); err == nil {
				t.Fatal("no error")
			}
			if result := domain.NewExecutionResult(s, nil); result.Status != tc.want {
				t.Fatalf("from the session alone: %s %q", result.Status, result.Error)
			}
			if err := s.BeginTurn("again", turnTools()); err != nil {
				t.Fatal(err)
			}
			if s.LastingFailure() != "" {
				t.Fatal("a new turn keeps the old failure")
			}
		})
	}
}
