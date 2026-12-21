package dto

// ExecutionJev is what an execution's calls to Jev, the TypeSafe judge,
// came to, beside the model's usage: the calls made, those Jev did not
// answer, and cost_usd, the dollars of the cost_calls whose provider
// reported a cost; null when none did, as through TypeSafe's own API,
// which is not a cost of zero.
type ExecutionJev struct {
	Calls     int      `json:"calls"`
	Failed    int      `json:"failed"`
	CostUSD   *float64 `json:"cost_usd"`
	CostCalls int      `json:"cost_calls"`
}
