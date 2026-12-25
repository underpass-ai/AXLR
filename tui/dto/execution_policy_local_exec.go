package dto

// ExecutionPolicyLocalExec narrows the commands local_exec runs.
type ExecutionPolicyLocalExec struct {
	RequirePrefix []ExecutionPolicyPrefixRule `json:"require_prefix"`
}
