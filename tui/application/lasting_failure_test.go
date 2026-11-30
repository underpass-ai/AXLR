package application

import (
	"context"
	"testing"

	"github.com/underpass-ai/AXLR/adapters/provider"
	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// Issue #267: a provider refusal that asking again will not fix (a bad
// key, an unknown model, no credits) ends the execution failed; one that
// passes by itself (a rate limit, a provider failure) and a request no
// candidate of the routing may take stay interrupted, resumable.
func TestALastingProviderFailureEndsTheExecutionFailed(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want domain.ExecutionStatus
	}{
		"unknown model":    {&provider.ProviderError{StatusCode: 400, Category: provider.CategoryInvalidRequest, Message: "nonexistent/model-xyz is not a valid model ID"}, domain.ExecutionFailed},
		"bad key":          {&provider.ProviderError{StatusCode: 401, Category: provider.CategoryAuthentication, Message: "User not found."}, domain.ExecutionFailed},
		"no credits":       {&provider.ProviderError{StatusCode: 402, Category: provider.CategoryInsufficientCredits}, domain.ExecutionFailed},
		"rate limited":     {&provider.ProviderError{StatusCode: 429, Category: provider.CategoryRateLimited}, domain.ExecutionInterrupted},
		"provider failure": {&provider.ProviderError{StatusCode: 503, Category: provider.CategoryProviderFailure}, domain.ExecutionInterrupted},
		"no candidate":     {&RouteUnavailableError{Summary: "local/m failed"}, domain.ExecutionInterrupted},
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
			err := u.Execute(context.Background(), &s, ignoreEvent)
			if err == nil {
				t.Fatal("no error")
			}
			if result := domain.NewExecutionResult(s, err); result.Status != tc.want || result.Error == "" {
				t.Fatalf("status %s error %q (session %s)", result.Status, result.Error, s.Status())
			}
		})
	}
}
