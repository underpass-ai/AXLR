package dto

// ExecutionPolicyPrefixRule names a program a command may run only right
// behind the prefix's words: flock <lock> cargo ….
type ExecutionPolicyPrefixRule struct {
	Program string   `json:"program"`
	Prefix  []string `json:"prefix"`
}
