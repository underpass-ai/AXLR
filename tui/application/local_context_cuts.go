package application

import (
	"sync"

	"github.com/underpass-ai/AXLR/tui/domain"
)

// localContextCutsKept bounds the sessions LocalContextCuts remembers: a
// service runs many sessions in one process, and a session it forgets only
// cuts afresh once.
const localContextCutsKept = 1024

// LocalContextCuts remembers, per session, where the last cut of a local
// model's request stopped: the transcript index before which every
// finished tool result goes out shortened to localCutExcerptBytes. The
// next requests shorten the same results the same way and send what came
// after them whole, so a local server reuses its prefix cache up to the
// latest result; a new cut starts where the last one stopped. Recomputed
// from the estimate on every request, the cut moved with the learned
// factor and with each new result, and every move re-read the prompt from
// the first result it changed (issue #313: ~46 s of first token per cut
// on a 262K window, 19 December 2026). It lives for the process: a
// resumed session cuts afresh, once.
type LocalContextCuts struct {
	mu    sync.Mutex
	until map[domain.SessionID]int
}

// at is where the session's last cut stopped; 0 without one.
func (c *LocalContextCuts) at(id domain.SessionID) int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.until[id]
}

// remember records where the cut of the session's request just sent
// stopped. A cut only moves forward.
func (c *LocalContextCuts) remember(id domain.SessionID, until int) {
	if c == nil || until <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.until == nil {
		c.until = map[domain.SessionID]int{}
	}
	if _, known := c.until[id]; !known && len(c.until) >= localContextCutsKept {
		for other := range c.until {
			delete(c.until, other)
			break
		}
	}
	c.until[id] = max(c.until[id], until)
}
