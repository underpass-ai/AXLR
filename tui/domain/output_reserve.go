package domain

import "errors"

// OutputReserve is what a local model's window keeps free of the prompt:
// Output for the reply, the most the server may generate, and Margin for
// the difference between the console's token count and the server's. The
// zero value knows no reply limit, and reserves a quarter of the window.
//
// Until 25 December 2026 every local window reserved that quarter: a
// 1,048,576-token window held back 262,144 tokens for replies of a few
// thousand, and a session was compacted, losing its server's prefix cache,
// long before it needed to be (issue #323).
type OutputReserve struct {
	output, margin int
}

const (
	// MinimumOutputTokens is the smallest reply limit: below it an answer
	// with one tool call may not fit.
	MinimumOutputTokens = 256
	// MaximumOutputMargin caps the margin derived from the window, a 64th
	// of it: the learned token scale already follows the server's count.
	MaximumOutputMargin = 8192
	outputMarginShare   = 64
)

// NewOutputReserve builds the reserve of a window whose replies are limited
// to output tokens; margin zero derives it from the window. The prompt must
// keep at least a quarter of the window.
func NewOutputReserve(window ContextWindow, output, margin int) (OutputReserve, error) {
	if output < MinimumOutputTokens {
		return OutputReserve{}, errors.New("an output reserve needs a reply limit")
	}
	if margin < 0 {
		return OutputReserve{}, errors.New("an output reserve's margin must not be negative")
	}
	reserve := OutputReserve{output: output, margin: margin}
	if window.Tokens()-output-reserve.marginOf(window) < window.Tokens()/4 {
		return OutputReserve{}, errors.New("the reply limit and its margin must leave a quarter of the window for the prompt")
	}
	return reserve, nil
}

// PromptCap is the most tokens a whole request (guidance, tool schemas and
// messages) may take in window. A window smaller than the one the reserve
// was built for, because the server serves less or a global cap lowers it,
// keeps a quarter for the prompt.
func (r OutputReserve) PromptCap(window ContextWindow) int {
	if r.output == 0 {
		return window.Tokens() / 4 * 3
	}
	return max(window.Tokens()-r.output-r.marginOf(window), window.Tokens()/4)
}

func (r OutputReserve) marginOf(window ContextWindow) int {
	if r.margin > 0 {
		return r.margin
	}
	return min(window.Tokens()/outputMarginShare, MaximumOutputMargin)
}
