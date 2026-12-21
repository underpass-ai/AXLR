package application

import (
	"context"
	"errors"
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

// finalChecks are the final-check events of a turn.
func finalChecks(events []Event) []FinalCheckOutcome {
	var outcomes []FinalCheckOutcome
	for _, e := range events {
		if e.Kind == EventFinalCheck && e.FinalCheck != nil {
			outcomes = append(outcomes, *e.FinalCheck)
		}
	}
	return outcomes
}

// Issue #315: a final check that was due says how it ended, in an event
// and in the app log, skipped with its reason included: until 19 December
// 2026 a skip left neither, and only a trace's count told it apart.
func TestJudgeFinalCheckSaysHowItEnded(t *testing.T) {
	requests, err := domain.NewExecutionBudget(0, 3, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	calls, err := domain.NewExecutionBudget(0, 0, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	refused := &GuardedJudgement{Port: &refusingJudge{}}
	_, _ = refused.Judge(context.Background(), JudgementQuestion{})
	for name, tc := range map[string]struct {
		port          JudgementPort
		turnToolCalls int
		budget        *domain.ExecutionBudget
		rounds, batch int
		want          FinalCheckOutcome
		log           string
	}{
		"passed":         {port: &judgeStub{verdict: JudgementVerdict{Yes: yes(0.9)}}, rounds: 1, batch: 2, want: FinalCheckOutcome{Status: FinalCheckPassed}, log: "Jev final check passed (90%)"},
		"doubted":        {port: &judgeStub{verdict: JudgementVerdict{Yes: yes(0.2)}}, rounds: 1, batch: 2, want: FinalCheckOutcome{Status: FinalCheckDoubted}, log: "Jev final check doubted the answer (20%)"},
		"failed":         {port: &judgeStub{err: errors.New("OpenRouter HTTP 503")}, rounds: 1, batch: 2, want: FinalCheckOutcome{Status: FinalCheckFailed, Error: "OpenRouter HTTP 503"}, log: "Jev final check failed: OpenRouter HTTP 503"},
		"no yes":         {port: &judgeStub{verdict: JudgementVerdict{Choice: "a"}}, rounds: 1, batch: 2, want: FinalCheckOutcome{Status: FinalCheckFailed, Error: "Jev gave no probability"}, log: "Jev final check failed"},
		"no calls":       {port: &judgeStub{}, turnToolCalls: 8, rounds: 1, batch: 8, want: FinalCheckOutcome{Status: FinalCheckSkipped, Reason: FinalCheckToolCallsSpent}, log: "Jev final check skipped: the request has no tool call left"},
		"budget's calls": {port: &judgeStub{}, budget: &calls, rounds: 2, batch: 5, want: FinalCheckOutcome{Status: FinalCheckSkipped, Reason: FinalCheckToolCallsSpent}, log: "skipped"},
		"no requests":    {port: &judgeStub{}, budget: &requests, rounds: 2, batch: 1, want: FinalCheckOutcome{Status: FinalCheckSkipped, Reason: FinalCheckRequestsSpent}, log: "Jev final check skipped: the execution's budget has no model request left"},
		"refused":        {port: refused, rounds: 1, batch: 1, want: FinalCheckOutcome{Status: FinalCheckSkipped, Reason: FinalCheckJevRefused}, log: "Jev final check skipped: Jev is refused"},
	} {
		t.Run(name, func(t *testing.T) {
			var lines []string
			_, _, events := judgedLongTurn(t, &Judge{Port: tc.port, FinalCheck: true}, tc.turnToolCalls, tc.budget, tc.rounds, tc.batch, func(u *AgentTurnUseCase) {
				u.Continue.Log = func(line string) { lines = append(lines, line) }
				u.Continue.Usage = usageLedgers{}
			})
			got := finalChecks(events)
			if len(got) > 0 {
				got[0].Yes = nil
			}
			if len(got) == 0 || got[0] != tc.want {
				t.Fatalf("final checks %+v, want %+v first", got, tc.want)
			}
			if len(lines) == 0 || !strings.Contains(lines[0], tc.log) {
				t.Fatalf("app log %q, want %q", lines, tc.log)
			}
		})
	}
}

// A request in which the person denied a call is not checked, and says so;
// a turn the check does not apply to, such as the follow-up after Jev's
// note, says nothing.
func TestJudgeFinalCheckSkipsThePersonsDecisionAloud(t *testing.T) {
	s := turnSession(t)
	if err := s.BeginTurn("lee calc.go", turnTools()); err != nil {
		t.Fatal(err)
	}
	if err := s.CompleteAssistant(assistant("", call("r1", "read"))); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordToolOutcome("r1", domain.DecisionDeny, domain.ToolOutcome{Content: "tool call denied by user: no", IsError: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.CompleteAssistant(assistant("No lo leí.")); err != nil {
		t.Fatal(err)
	}
	var events []Event
	record := func(e Event) error { events = append(events, e); return nil }
	u := ContinueTurnUseCase{Store: &memoryStore{}, Judge: &Judge{Port: &judgeStub{}, FinalCheck: true}}
	if _, err := checkFinalAnswer(context.Background(), &s, u, record); err != nil {
		t.Fatal(err)
	}
	if got := finalChecks(events); len(got) != 1 || got[0] != (FinalCheckOutcome{Status: FinalCheckSkipped, Reason: FinalCheckPersonDecided}) {
		t.Fatalf("final checks %+v", got)
	}
	events = nil
	if err := s.BeginTurn(root.Text(jevFinalPrefix+" check"), turnTools()); err != nil {
		t.Fatal(err)
	}
	if err := s.CompleteAssistant(assistant("Nothing is missing.")); err != nil {
		t.Fatal(err)
	}
	if _, err := checkFinalAnswer(context.Background(), &s, u, record); err != nil || len(events) != 0 {
		t.Fatalf("a follow-up reported %+v (%v)", events, err)
	}
}

// Under axlr-v2 the final check sends the request's evidence whole, every
// tool result in full, or not at all: a long turn whose evidence fits is
// checked, and one past one judgement's 24 KiB is skipped aloud, never
// cut to fit (lab parity).
func TestJudgeFinalCheckUnderAXLRv2OnLongTurns(t *testing.T) {
	budget, err := domain.NewExecutionBudget(0, 0, 120, 0)
	if err != nil {
		t.Fatal(err)
	}
	decisions := JudgeDecisions{Policy: JudgePolicyAXLRv2, Model: v2Model}
	stub := &judgeStub{verdict: JudgementVerdict{Model: v2Model, Yes: yes(0.9)}}
	_, _, events := judgedLongTurn(t, &Judge{Port: stub, FinalCheck: true, Decisions: decisions}, 0, &budget, 2, 20)
	if got := finalChecks(events); len(stub.questions) != 1 || len(got) != 1 || got[0].Status != FinalCheckPassed {
		t.Fatalf("40 short results under axlr-v2: Jev asked %d times, checks %+v", len(stub.questions), got)
	}
	stub = &judgeStub{verdict: JudgementVerdict{Model: v2Model, Yes: yes(0.9)}}
	var lines []string
	_, _, events = judgedLongTurn(t, &Judge{Port: stub, FinalCheck: true, Decisions: decisions}, 0, &budget, 3, 30, func(u *AgentTurnUseCase) {
		u.Continue.Log = func(line string) { lines = append(lines, line) }
		u.Tools = toolFunc(func(context.Context, domain.ToolIdentity, root.JSONValue) (domain.ToolOutcome, error) {
			return domain.ToolOutcome{Content: root.Text(strings.Repeat("page text ", 100))}, nil
		})
	})
	if got := finalChecks(events); len(stub.questions) != 0 || len(got) != 1 || got[0].Reason != FinalCheckEvidenceTooLarge || len(lines) != 1 || !strings.Contains(lines[0], "24 KiB") {
		t.Fatalf("90 page results under axlr-v2: Jev asked %d times, checks %+v, log %q", len(stub.questions), got, lines)
	}
}
