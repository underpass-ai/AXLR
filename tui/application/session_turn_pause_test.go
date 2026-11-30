package application

import (
	"context"
	"strings"
	"testing"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// Issue #261: a turn stopped at a card is not over. Its step is completed
// and its entry written once, when the decision ends the turn, with the
// calls as they ended; the exit of a run that left the card (--exec,
// exit 3) keeps the instance open for that decision.
func TestSessionTurnIsRecordedWhenTheDecisionEndsIt(t *testing.T) {
	engine := &fakeEngine{}
	c, store, journal, _ := sessionCeremonyFor(t, engine)
	requests := 0
	models := streamFunc(func(context.Context, root.CompletionRequest, func(root.Text) error) (root.CompletionResult, error) {
		requests++
		if requests == 1 {
			return assistant("", root.ToolCall{ID: "r1", Name: "local_exec", Arguments: mustObject(t, `{"program":"go","args":["test","./..."]}`)}), nil
		}
		return assistant("Done: the tests pass."), nil
	})
	tools := toolFunc(func(context.Context, domain.ToolIdentity, root.JSONValue) (domain.ToolOutcome, error) {
		return domain.ToolOutcome{Content: `{"exit_code":0,"stdout":"ok"}`}, nil
	})
	continued := ContinueTurnUseCase{Store: store, Models: models, Session: c}
	agent := AgentTurnUseCase{Continue: continued, Tools: tools}
	schema, _ := root.NewJSONObject([]byte(`{"type":"object"}`))
	exec, _ := domain.NewLocalToolIdentity("exec")
	s := turnSession(t)
	if err := s.BeginTurn("run the tests", []domain.AvailableTool{{Definition: root.ToolDefinition{Name: "local_exec", Parameters: schema}, Identity: exec}}); err != nil {
		t.Fatal(err)
	}
	c.BeginTurn(context.Background(), &s)
	if err := agent.Execute(context.Background(), &s, ignoreEvent); err != nil {
		t.Fatal(err)
	}
	if s.Status() != domain.StatusApproval {
		t.Fatalf("status %s, want a card", s.Status())
	}
	if len(engine.completed) != 0 || len(journal.entries) != 0 {
		t.Fatalf("the paused turn was recorded: %d completions, entries %+v", len(engine.completed), journal.entries)
	}
	// The run exits at the card; the instance stays open.
	if err := c.Close(context.Background(), &s, "exit"); err != nil {
		t.Fatal(err)
	}
	if instance, _ := s.Instance(); instance.Closed || instance.Fence == "" {
		t.Fatalf("the exit closed the waiting turn: %+v", instance)
	}
	resolve := ResolveToolUseCase{Store: store, Tools: tools, Validation: argumentValidationFunc(func(root.ToolDefinition, root.JSONValue) error { return nil }), Continue: continued}
	if err := resolve.Execute(context.Background(), &s, "r1", domain.DecisionApprove, ignoreEvent); err != nil {
		t.Fatal(err)
	}
	if s.Status() != domain.StatusComplete {
		t.Fatalf("status %s", s.Status())
	}
	instance, _ := s.Instance()
	if len(engine.completed) != 1 || instance.Turns != 1 || len(journal.entries) != 1 {
		t.Fatalf("completions %d turns %d entries %d", len(engine.completed), instance.Turns, len(journal.entries))
	}
	entry := journal.entries[0]
	evidence := strings.Join(entry.Evidence, "\n")
	if entry.Key != "axlr:turn:"+string(s.ID())+":0" || strings.Contains(evidence, "unknown") || !strings.Contains(evidence, "go test ./... — approve, completed") {
		t.Fatalf("entry %+v", entry)
	}
	// The run that ended the turn closes the instance.
	if err := c.Close(context.Background(), &s, "exit"); err != nil {
		t.Fatal(err)
	}
	if instance, _ := s.Instance(); !instance.Closed {
		t.Fatalf("not closed after the turn: %+v", instance)
	}
}
