package application

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/underpass-ai/AXLR/tui/domain"
)

// Issue #297: axlr_recall takes a history's continuation back, and leaves
// out, saying so, one sent outside a history or one no history gave.
func TestHostRecallPassesAHistoryContinuation(t *testing.T) {
	s := rememberSession(t, domain.ModeNormal)
	labels := &contextLabels{labels: map[domain.SessionID]domain.SessionLabel{s.Export().ID: {About: "project:AXLR"}}}
	recall := &recallStub{texts: map[string]string{"project:AXLR": "- x"}}
	u := HostToolUseCase{Recall: recall, Labels: labels}
	for _, tc := range []struct {
		arguments, sent string
		note            bool
	}{
		{`{"mode":"history","since":"2026-11-29","continuation":"from:project:AXLR:entry:observation:a"}`, "from:project:AXLR:entry:observation:a", false},
		{`{"mode":"history","continuation":"next"}`, "", true},
		{`{"question":"what changed?","continuation":"from:x"}`, "", true},
	} {
		outcome, err := u.Execute(context.Background(), s, recallIdentity(t), mustObject(t, tc.arguments))
		if err != nil || outcome.IsError {
			t.Fatalf("%s: %+v %v", tc.arguments, outcome, err)
		}
		var answer map[string]any
		_ = json.Unmarshal([]byte(outcome.Content), &answer)
		last := recall.requests[len(recall.requests)-1]
		if last.Continuation != tc.sent || (answer["note"] != nil) != tc.note {
			t.Fatalf("%s: sent %q answer %+v", tc.arguments, last.Continuation, answer)
		}
	}
}
