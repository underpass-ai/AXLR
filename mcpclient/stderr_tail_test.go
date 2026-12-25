package mcpclient

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"
)

// The reason is the end of what the child wrote, whole lines first, on one
// line; everything it wrote is passed on.
func TestStderrTailKeepsTheLastLines(t *testing.T) {
	if reason := (&stderrTail{}).reason(); reason != "" {
		t.Fatalf("%q", reason)
	}
	var passed bytes.Buffer
	tail := &stderrTail{next: &passed}
	written := strings.Repeat("an early line of the log\n", 1000) + "loading the configuration\n\n  config.yaml: no such file\n"
	for chunk := written; chunk != ""; {
		n := min(len(chunk), 700)
		if _, err := tail.Write([]byte(chunk[:n])); err != nil {
			t.Fatal(err)
		}
		chunk = chunk[n:]
	}
	reason := tail.reason()
	if passed.String() != written || !strings.HasSuffix(reason, "loading the configuration config.yaml: no such file") || len(reason) > stderrReason || strings.Contains(reason, "\n") {
		t.Fatalf("%d bytes passed, reason %q", passed.Len(), reason)
	}
	long := &stderrTail{}
	_, _ = long.Write([]byte(strings.Repeat("ñ", 1000)))
	if reason := long.reason(); !utf8.ValidString(reason) || !strings.HasSuffix(reason, "…") || len(reason) > stderrReason+len("…") {
		t.Fatalf("%q", reason)
	}
}
