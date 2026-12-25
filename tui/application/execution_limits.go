package application

import (
	"context"
	"time"

	"github.com/underpass-ai/AXLR/tui/domain"
)

// executionLimits is what a session that works for s runs under, with what
// its execution spent so far. A ledger that cannot be read leaves the spend
// at the calls the transcript shows.
func executionLimits(ctx context.Context, usage SessionUsagePort, s domain.Session, now time.Time) domain.ExecutionLimits {
	var ledger domain.UsageLedger
	if usage != nil {
		if loaded, err := usage.LoadUsage(ctx, s.ID()); err == nil {
			ledger = loaded
		}
	}
	return s.Limits(ledger, now)
}
