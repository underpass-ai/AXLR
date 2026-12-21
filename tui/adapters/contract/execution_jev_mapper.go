package contract

import (
	"github.com/underpass-ai/AXLR/tui/domain"
	"github.com/underpass-ai/AXLR/tui/dto"
)

// executionJev is the wire form of an execution's Jev calls: nil when it
// made none, and a null cost_usd when no call reported a cost, so an
// unknown cost never reads as zero.
func executionJev(usage domain.JevUsage) *dto.ExecutionJev {
	if usage.Calls == 0 {
		return nil
	}
	out := &dto.ExecutionJev{Calls: usage.Calls, Failed: usage.Failed, CostCalls: usage.CostCalls}
	if usage.CostCalls > 0 {
		cost := usage.CostUSD
		out.CostUSD = &cost
	}
	return out
}
