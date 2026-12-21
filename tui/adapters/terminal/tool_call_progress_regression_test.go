package terminal

import (
	"strings"
	"testing"
	"time"

	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// Issue #324: a tool call streamed after visible answer text (streamPending
// is false) and with argument-only deltas (empty name) must keep showing
// the tool, cumulative bytes and elapsed time.
func TestToolCallProgressSurvivesTextAndArgumentOnlyDeltas(t *testing.T) {
	m := sized()
	defer m.zones.Close()
	m.Busy = true
	m.operationID = 1
	m = update(m, application.Event{Kind: application.EventStreamStart})
	m = update(m, application.Event{Kind: application.EventTextDelta, Text: "working"})
	m = update(m, application.Event{Kind: application.EventProviderActivity, ProviderPhase: domain.ProviderToolCall})
	m = update(m, application.Event{Kind: application.EventToolCallProgress, ToolCallName: "local_write", ToolCallBytes: 100})
	m = update(m, application.Event{Kind: application.EventToolCallProgress, ToolCallBytes: 4300})
	m.toolCallStarted = time.Now().Add(-102 * time.Second)
	view := m.View().Content
	if !strings.Contains(view, "Preparing local_write") {
		t.Fatalf("footer lost the tool after text + argument-only delta:\n%s", view)
	}
	if !strings.Contains(view, "4.2\u00a0KB") {
		t.Fatalf("footer lost cumulative bytes:\n%s", view)
	}
	if !strings.Contains(view, "01:42") {
		t.Fatalf("footer shows no elapsed mm:ss for the call:\n%s", view)
	}
}

func TestToolCallProgressClearsOnCompletion(t *testing.T) {
	m := sized()
	defer m.zones.Close()
	m.Busy = true
	m.operationID = 1
	m = update(m, application.Event{Kind: application.EventStreamStart})
	m = update(m, application.Event{Kind: application.EventToolCallProgress, ToolCallName: "local_write", ToolCallBytes: 4300})
	if m.toolCallName == "" {
		t.Fatal("setup: no tool call recorded")
	}
	m = update(m, operationComplete{ID: 1, Session: *m.deps.Session})
	if m.toolCallName != "" || m.toolCallBytes != 0 || !m.toolCallStarted.IsZero() {
		t.Fatalf("progress survived completion: %q %d %v", m.toolCallName, m.toolCallBytes, m.toolCallStarted)
	}
}
