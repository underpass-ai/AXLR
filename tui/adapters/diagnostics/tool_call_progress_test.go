package diagnostics

import (
	"context"
	"testing"

	"github.com/underpass-ai/AXLR/tui/application"
)

// A second call to the same tool starts its argument count again: the
// name arrives once per call, and the footer must not keep counting the
// previous call's bytes (issue #324).
func TestToolCallProgressResetsForConsecutiveCallsToSameTool(t *testing.T) {
	var lastName string
	var lastBytes int
	ctx := application.WithToolCallProgress(context.Background(), func(name string, bytes int) {
		lastName, lastBytes = name, bytes
	})
	body := &streamBody{ctx: ctx}
	body.observeFrame([]byte(`{"choices":[{"delta":{"tool_calls":[{"function":{"name":"local_write","arguments":"{\"content\":\"hello\"}"}}]}}]}`))
	if lastName != "local_write" || lastBytes != len(`{"content":"hello"}`) {
		t.Fatalf("first call: %q %d", lastName, lastBytes)
	}
	body.observeFrame([]byte(`{"choices":[{"delta":{"tool_calls":[{"function":{"name":"local_write","arguments":"{\"content\":\"x\"}"}}]}}]}`))
	if lastName != "local_write" || lastBytes != len(`{"content":"x"}`) {
		t.Fatalf("second call kept counting: %q %d", lastName, lastBytes)
	}
}
