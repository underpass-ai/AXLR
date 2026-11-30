package application

import (
	"context"
	"errors"
	"testing"
	"time"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// Issue #291: a request the console makes for the session (the incident's
// reviewer) is itemized in the receipt and the ledger, refused past the
// execution's budget, and sent where the routing ranks first.
func TestTheSessionStreamMetersBoundsAndRoutesARequest(t *testing.T) {
	budget, _ := domain.NewExecutionBudget(0, 1, 0, 0)
	s := executionSession(t, budget, time.Now())
	var asked []root.ModelID
	receipts, ledgers := &memoryReceipts{}, usageLedgers{}
	stream := sessionStream{u: ContinueTurnUseCase{Models: modelsAsked(&asked), Store: &memoryStore{}, Receipts: receipts, Usage: ledgers}, session: s}
	req := root.CompletionRequest{Model: "test/model", Messages: []root.Message{{Role: root.RoleSystem, Content: "rubric"}, {Role: root.RoleUser, Content: "draft"}}}
	if _, err := stream.Stream(context.Background(), req, func(root.Text) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 1 || len(receipts.entries) != 2 || receipts.entries[0].Kind != domain.ReceiptRequestStarted || ledgers[s.ID()].Requests != 1 {
		t.Fatalf("asked %v receipts %+v ledger %+v", asked, receipts.entries, ledgers[s.ID()])
	}
	// The budget's one request is spent: the next is refused, never sent.
	_, err := stream.Stream(context.Background(), req, func(root.Text) error { return nil })
	var stop *domain.BudgetExceededError
	if !errors.As(err, &stop) || len(asked) != 1 {
		t.Fatalf("err %v asked %v", err, asked)
	}
	// Under a routing the request goes to the model it ranks first; under
	// one without remote providers, never off the host.
	routed := routedSession(t, domain.RoutingCost, false, "qwen-local", "anthropic/claude-haiku-5.5")
	asked = nil
	stream = sessionStream{u: ContinueTurnUseCase{Models: modelsAsked(&asked), Store: &memoryStore{}, Routing: gx10Facts}, session: routed}
	req.Model = "anthropic/claude-haiku-5.5"
	if _, err := stream.Stream(context.Background(), req, func(root.Text) error { return nil }); err != nil || len(asked) != 1 || asked[0] != "qwen-local" {
		t.Fatalf("err %v asked %v", err, asked)
	}
}
