package application

import (
	"context"
	"errors"
	"testing"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// Where forging is off the model is not offered it, a call to it is refused
// before anyone is asked, and a catalog's signed tool still installs.
func TestAnInstallOnlyRegistryTakesNoForgedTool(t *testing.T) {
	kept := &forgedMemory{}
	registry := InstallOnlyTools{ForgedToolsPort: kept}
	s := turnSession(t)
	if err := s.BeginTurn("allocate the seats", turnTools()); err != nil {
		t.Fatal(err)
	}
	var request root.CompletionRequest
	turn := ContinueTurnUseCase{Store: &memoryStore{}, Forge: registry, Catalog: newCatalogMemory(), Models: streamFunc(func(_ context.Context, req root.CompletionRequest, _ func(root.Text) error) (root.CompletionResult, error) {
		request = req
		return assistant("ok"), nil
	})}
	if err := turn.Execute(context.Background(), &s, ignoreEvent); err != nil {
		t.Fatal(err)
	}
	if requestHasTool(request, HostForgeToolName) || !requestHasTool(request, HostRunToolName) || !requestHasTool(request, HostInstallToolName) {
		t.Fatal("the request must offer running and installing, and no forging")
	}
	if err := forgedArgumentError(context.Background(), registry, nil, s, ForgeTool(), object(t, `{}`)); !errors.Is(err, ErrForgingOff) {
		t.Fatalf("%v", err)
	}
	if _, _, err := registry.Forge(context.Background(), "w", ForgedTool{Name: "mine"}, nil); !errors.Is(err, ErrForgingOff) || len(kept.tools) != 0 {
		t.Fatalf("%v %v", err, kept.tools)
	}
	outcome, err := (HostToolUseCase{Forge: registry, Catalog: newCatalogMemory()}).Execute(context.Background(), s, hostIdentity(t, domain.HostOperationInstallTool), object(t, `{"name":"seat_allocation"}`))
	if err != nil || outcome.IsError || len(kept.tools) != 1 {
		t.Fatalf("%s %v", outcome.Content, err)
	}
}
