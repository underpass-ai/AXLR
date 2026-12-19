package domain

import (
	"fmt"
	"time"
)

// ExecTimedOut is a process the runtime stopped at its timeout and saw
// gone: the kill reached its whole process tree, and every holder of its
// output closed it, so nothing it started is still running or writing.
// Result is what it wrote until then. A timeout without that proof is a
// timed_out Fault, whose effect stays unknown.
type ExecTimedOut struct {
	After  Timeout
	Result ExecResult
}

func (e *ExecTimedOut) Error() string {
	return fmt.Sprintf("process timed out after %d ms and was stopped", time.Duration(e.After).Milliseconds())
}
