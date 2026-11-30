package application

import (
	"context"
	"strings"
	"testing"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// Issue #272: when Jev's final check passes the answer, the memory
// reminder follows and its reply ends the request: Jev is not asked again
// about that reply.
func TestJevFinalCheckThatPassesIsNotRepeatedAfterTheReminder(t *testing.T) {
	stub := &judgeStub{verdict: JudgementVerdict{Yes: yes(0.9)}}
	var lasts []string
	u := agentWith(&Judge{Port: stub, FinalCheck: true}, func(_ context.Context, r root.CompletionRequest, _ func(root.Text) error) (root.CompletionResult, error) {
		last := string(r.Messages[len(r.Messages)-1].Content)
		lasts = append(lasts, last)
		switch len(lasts) {
		case 1:
			return assistant("", root.ToolCall{ID: "e1", Name: "local_edit", Arguments: mustObject(t, `{}`)}), nil
		case 2:
			return assistant("Done: the Mul comment now reads as asked."), nil
		case 3:
			if !strings.HasPrefix(last, MemoryReminderPrefix) {
				t.Fatalf("third request should carry the memory reminder: %q", last)
			}
			return assistant("Nothing durable came out of this request, so I recorded nothing."), nil
		}
		t.Fatalf("an extra model turn after %q", last)
		return root.CompletionResult{}, nil
	})
	u.Approval = approvesAll{}
	u.Tools = toolFunc(func(context.Context, domain.ToolIdentity, root.JSONValue) (domain.ToolOutcome, error) {
		return domain.ToolOutcome{Content: `{"status":"completed","output":{}}`}, nil
	})
	s := turnSession(t)
	if err := s.BeginTurn("change the comment of Mul", memoryTools(t)); err != nil {
		t.Fatal(err)
	}
	if err := u.Execute(context.Background(), &s, ignoreEvent); err != nil {
		t.Fatal(err)
	}
	if len(lasts) != 3 || len(stub.questions) != 1 || s.Status() != domain.StatusComplete {
		t.Fatalf("turns=%d judged=%d status=%s", len(lasts), len(stub.questions), s.Status())
	}
}
