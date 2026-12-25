package application

import (
	"context"
	"errors"

	"github.com/underpass-ai/AXLR/tui/domain"
)

// ErrCeremonyDefinitionDiffers means MADE publishes a pinned definition with
// another digest: driving it would follow steps this build does not know.
var ErrCeremonyDefinitionDiffers = errors.New("the definition published in MADE is not the one AXLR ships")

// Prepared checks that the ceremony a mode starts can begin: MADE answers and
// publishes the pinned definition, which it returns. Begin checks it again;
// a host asks here first to answer its caller before it accepts the work.
func (d *CeremonyDriver) Prepared(ctx context.Context, mode domain.WorkMode) (MissingDefinition, error) {
	spec, ok := ceremonySpecs[mode]
	if !ok {
		return MissingDefinition{}, errors.New("this mode starts no ceremony")
	}
	definition := MissingDefinition{Name: spec.definition, Version: spec.version}
	if d == nil || d.Engine == nil || d.Checks == nil {
		return definition, errors.New("MADE is not connected; ceremonies are unavailable")
	}
	return definition, d.Engine.Ready(ctx, spec.definition, spec.version)
}

// CeremonyPermitted refuses a session whose execution policy forbids
// axlr_step_done: its ceremony would start and never leave its first step.
func CeremonyPermitted(s domain.Session) error {
	policy, has := s.Policy()
	if !has {
		return nil
	}
	for _, tool := range HostTools() {
		if tool.Definition.Name != HostStepDoneName {
			continue
		}
		if len(policy.OfferedTools([]domain.AvailableTool{tool})) == 0 {
			return errors.New("the execution's policy does not allow " + string(HostStepDoneName) + ", which every ceremony step needs")
		}
	}
	return nil
}

// CeremonyStepState is the MADE state in which a step runs, "" for a step
// the console does not drive by name.
func CeremonyStepState(step string) string {
	for state, name := range stateSteps {
		if name == step {
			return state
		}
	}
	return ""
}
