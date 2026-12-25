package application

import (
	"context"
	"strings"
	"testing"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// A tool the policy leaves out is named as such, not as unknown, so the
// model stops asking for it; a tool that does not exist stays unknown.
func TestAxlrToolsSaysAToolIsWithheldByThePolicy(t *testing.T) {
	s := turnSession(t)
	host := HostToolUseCase{}
	tools := hostIdentity(t, domain.HostOperationTools)
	const name = "local_write"
	identity, err := domain.NewLocalToolIdentity("write")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.BeginTurn("make the file", []domain.AvailableTool{{Definition: root.ToolDefinition{Name: name, Parameters: object(t, `{"type":"object"}`)}, Identity: identity}}); err != nil {
		t.Fatal(err)
	}
	call := object(t, `{"name":"`+name+`"}`)
	if outcome, err := host.Execute(context.Background(), s, tools, call); err != nil || outcome.IsError {
		t.Fatalf("%s: %s, %v", name, outcome.Content, err)
	}
	policy, err := domain.NewExecutionPolicy(domain.PolicyActWithinPolicy, nil, []domain.PolicyRule{{Name: name}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetPolicy(policy); err != nil {
		t.Fatal(err)
	}
	outcome, err := host.Execute(context.Background(), s, tools, call)
	if err != nil || !outcome.IsError || !strings.Contains(string(outcome.Content), name+" is not available in this session: its policy or work mode leaves it out") {
		t.Fatalf("%s, %v", outcome.Content, err)
	}
	for _, other := range []string{`{"name":"no_such_tool"}`, `{"name":"no_such_tool","junk":1}`} {
		outcome, err := host.Execute(context.Background(), s, tools, object(t, other))
		if err != nil || !outcome.IsError || strings.Contains(string(outcome.Content), "leaves it out") {
			t.Fatalf("%s, %v", outcome.Content, err)
		}
	}
}
