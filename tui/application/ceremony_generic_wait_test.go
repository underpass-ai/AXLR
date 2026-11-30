package application

import (
	"context"
	"strings"
	"testing"
)

// gateEngine is qa_gate2: WORK with step work, "worked" to GATE, which has
// no step and whose "approved" waits for a person's guard, to COMPLETED.
type gateEngine struct {
	genericEngine
	approved bool
}

func (g *gateEngine) Inspect(context.Context, string) (CeremonyView, error) {
	g.calls = append(g.calls, "inspect")
	switch g.stateOf {
	case "", "WORK":
		g.stateOf = "WORK"
		if g.completedSteps("work") {
			return CeremonyView{State: "WORK", Enabled: []string{"worked"}}, nil
		}
		return CeremonyView{State: "WORK", Claimable: []string{"work"}}, nil
	case "GATE":
		if g.approved {
			return CeremonyView{State: "GATE", Enabled: []string{"approved"}}, nil
		}
		return CeremonyView{State: "GATE"}, nil
	}
	return CeremonyView{State: g.stateOf}, nil
}

func (g *gateEngine) Transition(_ context.Context, _, trigger string) (string, error) {
	g.calls = append(g.calls, "transition "+trigger)
	g.stateOf = map[string]string{"worked": "GATE", "approved": "COMPLETED"}[trigger]
	return g.stateOf, nil
}

// Issue #276: a ceremony that reaches a state waiting for a human guard
// keeps no step open: the console neither reminds the model nor cancels
// the ceremony as stalled, and once the guard is approved the next
// hand-back applies the transition MADE enables and ends the ceremony.
func TestGenericCeremonyWaitsForAHumanGuard(t *testing.T) {
	engine := &gateEngine{}
	d := CeremonyDriver{Engine: engine, Checks: &fakeChecks{}, Memory: &fakeMemory{}, Definitions: definitionsStub{definition: CeremonyDefinition{Name: "qa_gate2", Version: "1.0", Inputs: []string{"brief", "workspace"}, Initial: "WORK", Terminal: []string{"COMPLETED"},
		Steps: []DefinitionStep{{ID: "work", State: "WORK"}}, Prompts: map[string]string{"work": "Write the note."}}}}
	s := turnSession(t)
	if err := s.ChooseCeremony("qa_gate2", "1.0"); err != nil {
		t.Fatal(err)
	}
	if err := d.Begin(context.Background(), &s, "The note says: gate two."); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginTurn("The note says: gate two.", turnTools()); err != nil {
		t.Fatal(err)
	}
	result, err := d.StepDone(context.Background(), s, mustObject(t, `{"path":"notes/qa-gate.md"}`))
	if err != nil || !result.Accepted || result.Run == nil || !result.Run.WaitsOutside() || result.Run.Generic.Waiting != "GATE" || result.Run.Fence != "" {
		t.Fatalf("%+v %v", result, err)
	}
	run := *result.Run
	run.Reminded = true // even a step reminded once is no stalled step
	if err := s.SetCeremony(run); err != nil {
		t.Fatal(err)
	}
	if err := s.CompleteAssistant(assistant("The ceremony waits for your approval.")); err != nil {
		t.Fatal(err)
	}
	if reason := StalledReason(s); reason != "" {
		t.Fatalf("stalled: %s", reason)
	}
	if _, open := OpenStepIdle(s); open {
		t.Fatal("an open step is reported while the ceremony waits")
	}
	unreminded := s
	run.Reminded = false
	if err := unreminded.SetCeremony(run); err != nil {
		t.Fatal(err)
	}
	if reminded, err := remindOpenStep(context.Background(), &unreminded, &memoryStore{}, ignoreEvent); reminded || err != nil {
		t.Fatalf("reminded %v %v", reminded, err)
	}
	if note := CurrentStepNote(run, false); !strings.Contains(note, "waits in state GATE") {
		t.Fatalf("note %q", note)
	}
	// Continued before the person decided: still waiting, nothing completed again.
	result, err = d.StepDone(context.Background(), s, mustObject(t, `{}`))
	if err != nil || !result.Accepted || result.Run == nil || result.Run.Generic.Waiting != "GATE" {
		t.Fatalf("%+v %v", result, err)
	}
	engine.approved = true
	result, err = d.StepDone(context.Background(), s, mustObject(t, `{}`))
	if err != nil || !result.Accepted || result.Run != nil || !strings.Contains(string(result.Outcome.Content), `"ceremony":"COMPLETED"`) {
		t.Fatalf("%+v %v", result, err)
	}
	calls := strings.Join(engine.calls, ";")
	if strings.Count(calls, "complete work") != 1 || !strings.Contains(calls, "transition approved") || strings.Contains(calls, "cancel") {
		t.Fatalf("calls %v", engine.calls)
	}
}
