package domain

import "time"

// ExecutionLimits is what an execution puts on every session that works for
// it: the session a context cap opens, a plan's workers, a repair's clone
// and an exported bundle. Each part is nil when the execution lacks it.
type ExecutionLimits struct {
	Policy      *ExecutionPolicy
	Sandbox     *ExecutionSandbox
	Skills      *ExecutionSkills
	Routing     *ExecutionRouting
	Correlation *ExecutionCorrelation
	// Budget is the execution's budget with everything spent so far
	// carried, so the next session counts its own share from zero.
	Budget *ExecutionAccount
}

// Limits is what a session working for this one's execution runs under.
// ledger is this session's usage, which its share of the budget comes from.
func (s Session) Limits(ledger UsageLedger, now time.Time) ExecutionLimits {
	state := s.Export()
	limits := ExecutionLimits{Policy: state.Policy, Sandbox: state.Sandbox, Skills: state.Skills, Routing: state.Routing, Correlation: state.Correlation}
	if account := state.Budget; account != nil {
		limits.Budget = &ExecutionAccount{Budget: account.Budget, StartedAt: account.StartedAt, Carried: carriedSpend(s.BudgetSpend(ledger, now)), Stopped: account.Stopped}
	}
	return limits
}

// carriedSpend is a spend without its seconds, which every session counts
// from the execution's start.
func carriedSpend(spend ExecutionSpend) ExecutionSpend {
	return ExecutionSpend{Requests: spend.Requests, ToolCalls: spend.ToolCalls, USD: spend.USD}
}

// Inherit puts the session under limits.
func (s *Session) Inherit(limits ExecutionLimits) error {
	if limits.Policy != nil {
		if err := s.SetPolicy(*limits.Policy); err != nil {
			return err
		}
	}
	if limits.Sandbox != nil {
		if err := s.SetSandbox(*limits.Sandbox); err != nil {
			return err
		}
	}
	if limits.Skills != nil {
		if err := s.SetSkills(*limits.Skills); err != nil {
			return err
		}
	}
	if limits.Routing != nil {
		if err := s.SetRouting(*limits.Routing); err != nil {
			return err
		}
	}
	if limits.Correlation != nil {
		if err := s.SetCorrelation(*limits.Correlation); err != nil {
			return err
		}
	}
	if limits.Budget != nil {
		return s.InheritBudget(*limits.Budget, limits.Budget.Carried)
	}
	return nil
}

// CarryBudget makes everything the execution spent travel with the session:
// a console that lacks this session's ledger, where a bundle is imported,
// counts on from it.
func (s *Session) CarryBudget(ledger UsageLedger, now time.Time) {
	if s.state.Budget == nil {
		return
	}
	account := *s.state.Budget
	account.Carried = carriedSpend(s.BudgetSpend(ledger, now))
	account.Base = ExecutionSpend{ToolCalls: s.ToolCallsRun()}
	s.state.Budget = &account
}
