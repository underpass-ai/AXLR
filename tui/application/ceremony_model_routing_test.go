package application

import (
	"context"
	"errors"
	"testing"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// Issue #287: a ceremony's own model (the planner) goes outside the
// routing's ranking, but never off the host when the routing allows no
// remote provider.
func TestACeremonysOwnModelStaysOnTheHostUnderALocalRouting(t *testing.T) {
	for name, tc := range map[string]struct {
		model       string
		allowRemote bool
		asked       root.ModelID
	}{
		"remote planner, local routing":  {"anthropic/claude-haiku-5.5", false, ""},
		"local planner, local routing":   {"qwen-local", false, "qwen-local"},
		"remote planner, remote allowed": {"anthropic/claude-haiku-5.5", true, "anthropic/claude-haiku-5.5"},
	} {
		t.Run(name, func(t *testing.T) {
			var asked []root.ModelID
			u := ContinueTurnUseCase{Models: modelsAsked(&asked), Store: &memoryStore{}, Routing: gx10Facts}
			s := routedSession(t, domain.RoutingCost, tc.allowRemote, "qwen-local")
			if err := s.SetCeremony(domain.CeremonyRun{Definition: "axlr_plan", Version: "1.0", Instance: "axlr-x-1", Step: "decompose", Iteration: 1, Model: tc.model}); err != nil {
				t.Fatal(err)
			}
			err := u.Execute(context.Background(), &s, ignoreEvent)
			if tc.asked == "" {
				var refused *RouteUnavailableError
				if !errors.As(err, &refused) || len(asked) != 0 {
					t.Fatalf("err %v asked %v", err, asked)
				}
				return
			}
			if err != nil || len(asked) != 1 || asked[0] != tc.asked {
				t.Fatalf("err %v asked %v", err, asked)
			}
		})
	}
}
