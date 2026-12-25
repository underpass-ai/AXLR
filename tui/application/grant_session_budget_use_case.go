package application

import (
	"context"
	"errors"
	"fmt"

	"github.com/underpass-ai/AXLR/tui/domain"
)

// ErrNoSessionLimit refuses a grant where max_session_usd limits nothing.
var ErrNoSessionLimit = errors.New("sessions have no cost limit (max_session_usd is 0)")

// GrantSessionBudgetUseCase allows one session more dollars than
// max_session_usd. The ledger is updated atomically, so it can be granted
// while a turn records its requests.
type GrantSessionBudgetUseCase struct {
	Usage         SessionUsagePort
	MaxSessionUSD float64
}

// Check validates a grant without making it.
func (u GrantSessionBudgetUseCase) Check(usd float64) error {
	if u.MaxSessionUSD <= 0 {
		return ErrNoSessionLimit
	}
	if !(usd > 0 && usd <= domain.MaxBudgetGrantUSD) {
		return fmt.Errorf("usd must be more than 0 and at most %d", domain.MaxBudgetGrantUSD)
	}
	return nil
}

func (u GrantSessionBudgetUseCase) Execute(ctx context.Context, id domain.SessionID, usd float64) (domain.UsageLedger, error) {
	if u.Usage == nil {
		return domain.UsageLedger{}, errors.New("grant budget requires a usage store")
	}
	if err := u.Check(usd); err != nil {
		return domain.UsageLedger{}, err
	}
	return u.Usage.UpdateUsage(ctx, id, func(l *domain.UsageLedger) { l.Raise(usd) })
}
