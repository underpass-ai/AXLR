package mcpclient

import (
	"io"
	"strings"
	"sync"
	"unicode/utf8"
)

const (
	stderrTailBytes = 4 << 10
	stderrReason    = 400
)

// stderrTail keeps the end of what a stdio child writes to standard error
// and passes it on, so that a child that ends before it answers says why.
type stderrTail struct {
	mu   sync.Mutex
	next io.Writer
	data []byte
}

func (t *stderrTail) Write(p []byte) (int, error) {
	t.mu.Lock()
	t.data = append(t.data, p...)
	if extra := len(t.data) - stderrTailBytes; extra > 0 {
		t.data = append([]byte(nil), t.data[extra:]...)
	}
	t.mu.Unlock()
	if t.next != nil {
		return t.next.Write(p)
	}
	return len(p), nil
}

// reason is the last lines the child wrote, on one line and bounded; "" when
// it wrote none.
func (t *stderrTail) reason() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	var kept []string
	size := 0
	lines := strings.Split(strings.ToValidUTF8(string(t.data), ""), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		if size += len(line) + 1; size > stderrReason && len(kept) > 0 {
			break
		}
		kept = append([]string{line}, kept...)
	}
	text := strings.Join(kept, " ")
	if len(text) > stderrReason {
		cut := stderrReason
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut] + "…"
	}
	return text
}
