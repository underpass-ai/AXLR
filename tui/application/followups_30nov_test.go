package application

import (
	"context"
	"errors"
	"strings"
	"testing"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// Issue #261: the sweep at a launch does not abandon a turn stopped at a
// card; the --decide that ends it writes its record.
func TestSweepSparesATurnWaitingForADecision(t *testing.T) {
	engine := &fakeEngine{}
	c, store, _, _ := sessionCeremonyFor(t, engine)
	lister := &listerStub{memoryStore: store, sessions: map[domain.SessionID]domain.Session{}, held: map[domain.SessionID]bool{}}
	workspace := domain.Workspace(t.TempDir())
	s, err := domain.NewSession("a123456789abcdef0123456789abcdef", workspace, "test/model")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.BeginTurn("x", turnTools()); err != nil {
		t.Fatal(err)
	}
	if err := s.CompleteAssistant(assistant("", call("r1", "read"))); err != nil {
		t.Fatal(err)
	}
	if err := s.SetInstance(domain.SessionInstance{Instance: "axlr-session-a", Turns: 0, Fence: "fence-turn"}); err != nil {
		t.Fatal(err)
	}
	if s.Status() != domain.StatusApproval {
		t.Fatalf("status %s", s.Status())
	}
	lister.sessions[s.ID()] = s
	ended, err := c.SweepAbandoned(context.Background(), lister, workspace, "c123456789abcdef0123456789abcdef")
	if err != nil || ended != 0 || len(engine.calls) != 0 {
		t.Fatalf("ended %d %v calls %v", ended, err, engine.calls)
	}
}

// Issue #263: a tolerant session runs "git status" sent as the program as
// git; the policy judges it as git too.
func TestPolicyJudgesTheCommandATolerantSessionRuns(t *testing.T) {
	policy, err := domain.NewExecutionPolicy(domain.PolicyActWithinPolicy, nil, []domain.PolicyRule{{Name: "local_exec", Arguments: map[string]string{"program": "git"}}})
	if err != nil {
		t.Fatal(err)
	}
	s := policySession(t, policy)
	tool, _ := toolByName(s.ToolSnapshot(), "local_exec")
	for _, program := range []string{"git status --short", "`git status`", "git"} {
		if verdict, reason := policyVerdict(s, tool, mustObject(t, `{"program":`+strconvQuote(program)+`,"args":[]}`)); verdict != domain.PolicyForbid {
			t.Fatalf("%q: verdict %d %q", program, verdict, reason)
		}
	}
	if verdict, _ := policyVerdict(s, tool, mustObject(t, `{"program":"ls -la","args":[]}`)); verdict == domain.PolicyForbid {
		t.Fatal("ls forbidden by a rule on git")
	}
}

func toolByName(snapshot []domain.AvailableTool, name root.ToolName) (domain.AvailableTool, bool) {
	for _, tool := range snapshot {
		if tool.Definition.Name == name {
			return tool, true
		}
	}
	return domain.AvailableTool{}, false
}

// refusingGate is qa_gate2 whose orchestrator refuses the approved move.
type refusingGate struct{ gateEngine }

func (g *refusingGate) Transition(ctx context.Context, instance, trigger string) (string, error) {
	if trigger == "approved" {
		g.calls = append(g.calls, "transition refused "+trigger)
		return "", errors.New("refused: role AXLR may not apply approved")
	}
	return g.gateEngine.Transition(ctx, instance, trigger)
}

// Issue #276: when the orchestrator refuses the move a waiting ceremony
// resumes with, the ceremony keeps waiting and the model reads why.
func TestAWaitingCeremonyKeepsWaitingWhenTheMoveIsRefused(t *testing.T) {
	engine := &refusingGate{}
	d := CeremonyDriver{Engine: engine, Checks: &fakeChecks{}, Memory: &fakeMemory{}, Definitions: definitionsStub{definition: CeremonyDefinition{Name: "qa_gate2", Version: "1.0", Inputs: []string{"brief", "workspace"}, Initial: "WORK", Terminal: []string{"COMPLETED"},
		Steps: []DefinitionStep{{ID: "work", State: "WORK"}}, Prompts: map[string]string{"work": "Write the note."}}}}
	s := turnSession(t)
	if err := s.ChooseCeremony("qa_gate2", "1.0"); err != nil {
		t.Fatal(err)
	}
	if err := d.Begin(context.Background(), &s, "gate"); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginTurn("gate", turnTools()); err != nil {
		t.Fatal(err)
	}
	result, err := d.StepDone(context.Background(), s, mustObject(t, `{"path":"n.md"}`))
	if err != nil || result.Run == nil || !result.Run.WaitsOutside() {
		t.Fatalf("%+v %v", result, err)
	}
	if err := s.SetCeremony(*result.Run); err != nil {
		t.Fatal(err)
	}
	engine.approved = true
	result, err = d.StepDone(context.Background(), s, mustObject(t, `{}`))
	if err != nil || !result.Accepted || result.Run == nil || !result.Run.WaitsOutside() || !strings.Contains(string(result.Outcome.Content), "refused transition approved") {
		t.Fatalf("%+v %v", result, err)
	}
}
