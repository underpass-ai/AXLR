package dto

// ExecOutput is what a process wrote and how it ended. TimedOut marks the
// output of a timed_out exec whose process the runtime stopped and saw
// gone: the output up to the timeout, a definite end rather than an
// unknown one.
type ExecOutput struct {
	ExitCode       int    `json:"exit_code"`
	Stdout         string `json:"stdout"`
	Stderr         string `json:"stderr"`
	CapturedBytes  int    `json:"captured_bytes"`
	DiscardedBytes int64  `json:"discarded_bytes"`
	Truncated      bool   `json:"truncated"`
	TimedOut       bool   `json:"timed_out,omitempty"`
}
