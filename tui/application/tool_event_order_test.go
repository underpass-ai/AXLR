package application

import (
	"context"
	"strings"
	"testing"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// Issue #266: every call of an answer has its request event, with its
// arguments, before its outcome: the ones refused at the head before any
// other ran (two in a row here) as much as a later one; and none twice.
func TestEveryCallIsRequestedBeforeItsOutcome(t *testing.T) {
	policy, _ := domain.NewExecutionPolicy(domain.PolicyObserve, []domain.PolicyRule{{Name: "local_read"}}, nil)
	s := policySession(t, policy)
	requests := 0
	u := AgentTurnUseCase{Continue: ContinueTurnUseCase{Store: &memoryStore{}, Validation: argumentValidationFunc(func(root.ToolDefinition, root.JSONValue) error { return nil }), Models: streamFunc(func(context.Context, root.CompletionRequest, func(root.Text) error) (root.CompletionResult, error) {
		requests++
		if requests == 1 {
			return assistant("", argued("e1", "local_exec", `{"program":"touch","args":["x"],"why":"asked"}`), argued("e2", "local_exec", `{"program":"touch","args":["y"],"why":"asked"}`), argued("r1", "local_read", `{"path":"README.md"}`), argued("e3", "local_exec", `{"program":"touch","args":["z"],"why":"asked"}`)), nil
		}
		return assistant("done"), nil
	})}, Approval: approvalFunc(func(domain.ToolIdentity) bool { return false }), Tools: executionFunc(func(context.Context, domain.ToolIdentity, root.JSONValue) (domain.ToolOutcome, error) {
		return domain.ToolOutcome{Content: "contents"}, nil
	})}
	seen := map[root.ToolCallID][]string{}
	arguments := map[root.ToolCallID]string{}
	err := u.Execute(context.Background(), &s, func(e Event) error {
		if e.Kind == EventToolActivity {
			step := "completed"
			if e.Tool.Outcome == nil {
				step = "requested"
				arguments[e.Tool.Call.ID] = string(e.Tool.Call.Arguments.Bytes())
			}
			seen[e.Tool.Call.ID] = append(seen[e.Tool.Call.ID], step)
		}
		return nil
	})
	if err != nil || s.Status() != domain.StatusComplete {
		t.Fatalf("%v %s", err, s.Status())
	}
	for _, id := range []root.ToolCallID{"e1", "e2", "r1", "e3"} {
		if strings.Join(seen[id], ",") != "requested,completed" {
			t.Fatalf("%s: events %v (all %v)", id, seen[id], seen)
		}
	}
	if !strings.Contains(arguments["e1"], `"touch"`) {
		t.Fatalf("e1 requested without its arguments: %q", arguments["e1"])
	}
}
