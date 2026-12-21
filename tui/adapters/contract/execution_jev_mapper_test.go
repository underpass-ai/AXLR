package contract

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/underpass-ai/AXLR/tui/domain"
)

// Issue #318: the result and the receipt carry Jev's calls beside the
// model's usage, a null cost_usd when no call reported one (TypeSafe's own
// API) and no jev at all when Jev was not called.
func TestTheResultAndTheReceiptCarryJevsCalls(t *testing.T) {
	for jev, want := range map[domain.JevUsage]string{
		{Calls: 3, Failed: 1, CostUSD: 0.25, CostCalls: 2}: `"usage":{"requests":0,"prompt_tokens":0,"cached_tokens":0,"cache_write_tokens":0,"completion_tokens":0,"reasoning_tokens":0,"cost_usd":0,"cost_requests":0,"unmetered_requests":0},"jev":{"calls":3,"failed":1,"cost_usd":0.25,"cost_calls":2},`,
		{Calls: 2}: `"jev":{"calls":2,"failed":0,"cost_usd":null,"cost_calls":0}`,
		{}:         `"unmetered_requests":0},"artifacts":[]}`,
	} {
		result, err := json.Marshal(ExecutionResult(domain.ExecutionResult{Status: domain.ExecutionCompleted, Jev: jev}))
		if err != nil || !strings.Contains(string(result), want) {
			t.Fatalf("result %s, want it to contain %s (%v)", result, want, err)
		}
		receipt, err := json.Marshal(ExecutionReceipt(domain.ExecutionReceipt{Status: domain.ExecutionCompleted, Jev: jev}))
		jevField := `"jev":`
		if err != nil || strings.Contains(string(receipt), jevField) != (jev.Calls > 0) {
			t.Fatalf("receipt %s for %+v (%v)", receipt, jev, err)
		}
		if jev.Calls > 0 && !strings.Contains(string(receipt), `"unmetered_requests":0},"jev":{"calls":`) {
			t.Fatalf("receipt %s: jev does not follow total", receipt)
		}
	}
}
