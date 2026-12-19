package application

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// judgedLongTurn runs one request whose model makes rounds answers of batch
// calls each, then answers; the console's note to the model after that
// answer, if any, is returned with the session and the events. configure
// changes the use case before the turn.
func judgedLongTurn(t *testing.T, judge *Judge, turnToolCalls int, budget *domain.ExecutionBudget, rounds, batch int, configure ...func(*AgentTurnUseCase)) (domain.Session, string, []Event) {
	t.Helper()
	calls := 0
	var note string
	u := agentWith(judge, func(_ context.Context, r root.CompletionRequest, _ func(root.Text) error) (root.CompletionResult, error) {
		calls++
		if calls <= rounds {
			var answer []root.ToolCall
			for i := 0; i < batch; i++ {
				answer = append(answer, call(root.ToolCallID(fmt.Sprintf("r%d-%d", calls, i)), "read"))
			}
			return assistant("", answer...), nil
		}
		if calls == rounds+1 {
			return assistant("Read them all."), nil
		}
		note = string(r.Messages[len(r.Messages)-1].Content)
		return assistant("Nothing is missing."), nil
	})
	u.Continue.TurnToolCalls = turnToolCalls
	u.Approval = approvesAll{}
	u.Tools = toolFunc(func(context.Context, domain.ToolIdentity, root.JSONValue) (domain.ToolOutcome, error) {
		return domain.ToolOutcome{Content: `{"status":"completed","error":null,"output":{}}`}, nil
	})
	for _, each := range configure {
		each(&u)
	}
	s := turnSession(t)
	if budget != nil {
		if err := s.SetBudget(*budget, time.Now(), domain.UsageLedger{}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.BeginTurn("read the files", turnTools()); err != nil {
		t.Fatal(err)
	}
	var events []Event
	if err := u.Execute(context.Background(), &s, func(e Event) error { events = append(events, e); return nil }); err != nil {
		t.Fatal(err)
	}
	if s.RequestCallsUsed() != rounds*batch {
		t.Fatalf("the request made %d calls, want %d", s.RequestCallsUsed(), rounds*batch)
	}
	return s, note, events
}

// Issue #315: on 19 December 2026 headless runs whose --budget raised the
// tool calls past the 32-call turn allowance made 75 to 227 calls and Jev
// checked none of their final answers, though short turns were checked
// every time: the final check counted what the request had left against
// turn_tool_calls, not against the execution's allowance the turn ran
// under.
func TestJudgeFinalCheckRunsOnTurnsPastTheDefaultAllowance(t *testing.T) {
	budget, err := domain.NewExecutionBudget(0, 0, 120, 0)
	if err != nil {
		t.Fatal(err)
	}
	stub := &judgeStub{verdict: JudgementVerdict{Yes: yes(0.2)}}
	s, note, _ := judgedLongTurn(t, &Judge{Port: stub, FinalCheck: true}, 0, &budget, 3, 30)
	if len(stub.questions) != 1 || !strings.HasPrefix(note, jevFinalPrefix) || !strings.Contains(note, "30 tool calls left") || s.Status() != domain.StatusComplete {
		t.Fatalf("90 calls under a budget of 120: Jev asked %d times, note %q, status %s", len(stub.questions), note, s.Status())
	}
	// A turn past 32 calls under turn_tool_calls alone is checked too.
	stub = &judgeStub{verdict: JudgementVerdict{Yes: yes(0.9)}}
	if _, _, _ = judgedLongTurn(t, &Judge{Port: stub, FinalCheck: true}, 100, nil, 2, 30); len(stub.questions) != 1 {
		t.Fatalf("60 calls under turn_tool_calls 100: Jev asked %d times", len(stub.questions))
	}
}

// The long turns of issue #315 ran on a local model whose requests folded
// the turn's oldest steps (#311): the fold changes only what is sent, so
// the check still finds the person's request and counts its calls.
func TestJudgeFinalCheckRunsOnALongTurnThatFolded(t *testing.T) {
	const cap = 8192
	budget, err := domain.NewExecutionBudget(0, 0, 120, 0)
	if err != nil {
		t.Fatal(err)
	}
	stub := &judgeStub{verdict: JudgementVerdict{Yes: yes(0.9)}}
	_, _, events := judgedLongTurn(t, &Judge{Port: stub, FinalCheck: true}, 0, &budget, 40, 1, func(u *AgentTurnUseCase) {
		u.Continue.Successor, u.Continue.Tokens = &successorStub{}, &byteCounter{}
		u.Continue.LocalModel = func(root.ModelID) bool { return true }
		u.Continue.ContextCap = func(root.ModelID) int { return cap }
		u.Continue.Windows = windowsFunc(func(root.ModelID) domain.ContextWindow { return domain.ContextWindow(cap / 3 * 4) })
		u.Tools = toolFunc(func(context.Context, domain.ToolIdentity, root.JSONValue) (domain.ToolOutcome, error) {
			return domain.ToolOutcome{Content: root.Text(strings.Repeat("page text ", 470))}, nil
		})
	})
	folded := false
	for _, e := range events {
		folded = folded || e.Kind == EventContextCompacted
	}
	if !folded || len(stub.questions) != 1 {
		t.Fatalf("40 folded calls: folded %v, Jev asked %d times", folded, len(stub.questions))
	}
}
