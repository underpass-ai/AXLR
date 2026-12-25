package application

import (
	"context"
	"errors"
	"strings"
	"testing"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

func TestPreparedNamesTheDefinitionItCannotFind(t *testing.T) {
	missing := NotPreparedError(MissingDefinition{Name: "axlr_debug", Version: "2.0"})
	d := &CeremonyDriver{Engine: &fakeEngine{ready: missing}, Checks: &fakeChecks{}}
	if definition, err := d.Prepared(context.Background(), domain.ModeDebug); !errors.Is(err, ErrCeremonyNotPrepared) || definition.Name != "axlr_debug" || definition.Version != "2.0" {
		t.Fatalf("%+v %v", definition, err)
	}
	if _, err := (*CeremonyDriver)(nil).Prepared(context.Background(), domain.ModeDebug); err == nil {
		t.Fatal("no MADE, no ceremony")
	}
	if _, err := d.Prepared(context.Background(), domain.ModeReview); err == nil {
		t.Fatal("review starts no ceremony")
	}
}

// The console runs the check command a step proposes, so the execution's
// policy judges it as the local_exec it is, before any card.
func TestThePolicyJudgesAProposedCheckCommand(t *testing.T) {
	policy, err := domain.NewExecutionPolicy(domain.PolicyActWithinPolicy, nil, []domain.PolicyRule{{Name: "local_exec", Arguments: map[string]string{"program": "git"}}})
	if err != nil {
		t.Fatal(err)
	}
	exec := domain.AvailableTool{Identity: localIdentity("exec"), Definition: root.ToolDefinition{Name: "local_exec", Parameters: mustObject(t, `{"type":"object"}`)}}
	var done domain.AvailableTool
	for _, tool := range HostTools() {
		if tool.Definition.Name == HostStepDoneName {
			done = tool
		}
	}
	s := debugSession(t)
	if err := s.SetPolicy(policy); err != nil {
		t.Fatal(err)
	}
	if err := CeremonyPermitted(s); err != nil {
		t.Fatal(err)
	}
	d := &CeremonyDriver{Engine: &fakeEngine{}, Checks: &fakeChecks{}}
	if err := d.Begin(context.Background(), &s, "it fails"); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginTurn("it fails", []domain.AvailableTool{exec, done}); err != nil {
		t.Fatal(err)
	}
	for program, refused := range map[string]bool{"git": true, "python3": false} {
		refusal, forbidden := policyRefusal(s, done, mustObject(t, `{"check_command":{"program":"`+program+`","args":["x"]},"expected":"a","observed":"b"}`))
		if forbidden != refused || refused && !strings.Contains(refusal.Error(), "check_command") {
			t.Errorf("%s: %v %v", program, forbidden, refusal)
		}
	}
	observe, err := domain.NewExecutionPolicy(domain.PolicyObserve, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	watching := debugSession(t)
	if err := watching.SetPolicy(observe); err != nil {
		t.Fatal(err)
	}
	if CeremonyPermitted(watching) == nil {
		t.Error("an observing execution cannot hand a step back")
	}
}
