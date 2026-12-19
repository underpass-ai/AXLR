package domain

// JevUsage is what an execution's calls to Jev, the TypeSafe judge, came
// to, read from its sessions' receipt journals: the calls made, those Jev
// did not answer (an error, a refusal, a timeout, a cancellation), and
// the dollars of the CostCalls whose provider reported a cost. OpenRouter
// reports one; TypeSafe's own API does not, and a call without one is
// not a free call. Until 19 December 2026 neither the receipt nor the
// result counted Jev at all (issue #318).
type JevUsage struct {
	Calls     int
	Failed    int
	CostUSD   float64
	CostCalls int
}

// Add counts the Jev calls of one session's journal.
func (u *JevUsage) Add(entries []ReceiptEntry) {
	for _, entry := range entries {
		if entry.Kind != ReceiptJudgementEnded {
			continue
		}
		u.Calls++
		if entry.Status != ReceiptRequestCompleted {
			u.Failed++
		}
		if entry.Usage.CostKnown && entry.Usage.Cost >= 0 {
			u.CostUSD += entry.Usage.Cost
			u.CostCalls++
		}
	}
}
