package domain

import (
	"fmt"
	"testing"
	"time"

	axlr "github.com/underpass-ai/AXLR/domain"
)

func budgetSession(t *testing.T) Session {
	t.Helper()
	s, err := NewSession("0123456789abcdef0123456789abcdef", Workspace(t.TempDir()), "test/model")
	must(t, err)
	must(t, s.BeginTurn("go", catalog(t)))
	return s
}

// answerCalls completes one answer with n calls and records their results.
func answerCalls(t *testing.T, s *Session, limit int, prefix string, n int) error {
	t.Helper()
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("%s%d", prefix, i)
	}
	if err := s.CompleteAssistantWithin(completion(t, ids...), limit); err != nil {
		return err
	}
	for _, id := range ids {
		must(t, s.RecordToolOutcome(axlr.ToolCallID(id), DecisionApprove, ToolOutcome{Content: "ok"}))
	}
	return nil
}

func TestTheTurnLimitIsTheConfiguredOne(t *testing.T) {
	s := budgetSession(t)
	must(t, answerCalls(t, &s, 10, "a", 9))
	if left, limit := s.CallsLeft(10); left != 1 || limit != 10 {
		t.Fatalf("left %d of %d", left, limit)
	}
	must(t, answerCalls(t, &s, 10, "b", 1))
	if err := s.CompleteAssistantWithin(completion(t, "c0", "c1"), 10); err != ErrToolCallLimit {
		t.Fatalf("over the configured limit: %v", err)
	}
	// A compact step keeps its smaller budget under a larger turn limit, and
	// a smaller turn limit bounds it.
	run := CeremonyRun{Compact: true}
	if run.StepCallLimit(64) != CompactStepCalls || run.StepCallLimit(10) != 10 || (CeremonyRun{}).StepCallLimit(64) != 64 {
		t.Fatal("step limits")
	}
}

// An execution's tool_calls budget governs its one turn when it is larger
// than turn_tool_calls (13 November 2026: a run with 120 stopped at 32).
func TestAnExecutionBudgetRaisesTheTurnLimit(t *testing.T) {
	s := budgetSession(t)
	budget, err := NewExecutionBudget(0, 0, 40, 0)
	must(t, err)
	must(t, s.SetBudget(budget, time.Now(), UsageLedger{}))
	must(t, answerCalls(t, &s, 32, "a", 35))
	if left, limit := s.CallsLeft(32); left != 5 || limit != 40 {
		t.Fatalf("left %d of %d", left, limit)
	}
	small := budgetSession(t)
	budget, err = NewExecutionBudget(0, 0, 8, 0)
	must(t, err)
	must(t, small.SetBudget(budget, time.Now(), UsageLedger{}))
	if _, limit := small.CallsLeft(32); limit != 32 {
		t.Fatalf("a smaller execution budget leaves the turn limit: %d", limit)
	}
}

// What a request has left for a Jev follow-up is counted against the
// allowance the turn runs under, the execution's when it is larger, and
// never past what the execution's own tool_calls leave (issue #315).
func TestRequestCallsLeftFollowTheTurnsAllowance(t *testing.T) {
	s := budgetSession(t)
	must(t, answerCalls(t, &s, 32, "a", 20))
	if left := s.RequestCallsLeft(32); left != 12 {
		t.Fatalf("without a budget: %d left, want 12", left)
	}
	raised := budgetSession(t)
	budget, err := NewExecutionBudget(0, 0, 120, 0)
	must(t, err)
	must(t, raised.SetBudget(budget, time.Now(), UsageLedger{}))
	for _, prefix := range []string{"a", "b", "c"} {
		must(t, answerCalls(t, &raised, 32, prefix, 30))
	}
	if left := raised.RequestCallsLeft(32); left != 30 {
		t.Fatalf("90 calls under tool_calls 120: %d left, want 30", left)
	}
	small := budgetSession(t)
	budget, err = NewExecutionBudget(0, 0, 10, 0)
	must(t, err)
	must(t, small.SetBudget(budget, time.Now(), UsageLedger{}))
	must(t, answerCalls(t, &small, 32, "a", 9))
	if left := small.RequestCallsLeft(32); left != 1 {
		t.Fatalf("9 calls under tool_calls 10: %d left, want 1", left)
	}
	must(t, answerCalls(t, &small, 32, "b", 1))
	if left := small.RequestCallsLeft(32); left != 0 {
		t.Fatalf("the budget's calls spent: %d left, want 0", left)
	}
}

// A budget note joins the running turn without restarting the budget, and a
// saved transcript with one replays to the same count.
func TestABudgetNoteJoinsTheTurnWithoutRestartingTheBudget(t *testing.T) {
	s := budgetSession(t)
	must(t, answerCalls(t, &s, MaxTurnToolCalls, "a", 3))
	if err := s.Note("plain text"); err == nil {
		t.Fatal("a note that is not a budget note was accepted")
	}
	must(t, s.Note(BudgetNotePrefix+" 2 tool calls left in this turn."))
	must(t, answerCalls(t, &s, MaxTurnToolCalls, "b", 2))
	if count := s.Export().TurnCallCount; count != 5 {
		t.Fatalf("turn count %d after a note", count)
	}
	restored, err := RestoreSession(s.Export())
	if err != nil {
		t.Fatal(err)
	}
	if restored.Export().TurnCallCount != 5 {
		t.Fatalf("restored count %d", restored.Export().TurnCallCount)
	}
	must(t, s.CompleteAssistantWithin(completion(t, "c0"), MaxTurnToolCalls))
	if err := s.Note(BudgetNotePrefix + " late"); err == nil {
		t.Fatal("a note was accepted with calls pending")
	}
}

// A Jev follow-up gets what the person's request left of the allowance, not
// a new one, and a saved session with one replays to the same count. On 14
// October 2026, with turn_tool_calls 8, a request used 8 calls and its Jev
// follow-up ran 8 more.
func TestAJevFollowUpGetsWhatTheRequestLeft(t *testing.T) {
	s := budgetSession(t)
	must(t, answerCalls(t, &s, 8, "a", 5))
	must(t, s.CompleteAssistantWithin(completion(t), 8))
	if used := s.RequestCallsUsed(); used != 5 {
		t.Fatalf("request used %d calls", used)
	}
	must(t, s.BeginTurn(JevNotePrefix+" check", s.ToolSnapshot()))
	if left, limit := s.CallsLeft(8); left != 3 || limit != 3 {
		t.Fatalf("follow-up has %d of %d", left, limit)
	}
	must(t, answerCalls(t, &s, 8, "b", 3))
	if err := s.CompleteAssistantWithin(completion(t, "c0"), 8); err != ErrToolCallLimit {
		t.Fatalf("a follow-up past the request's allowance: %v", err)
	}
	restored, err := RestoreSession(s.Export())
	if err != nil {
		t.Fatal(err)
	}
	if left, _ := restored.CallsLeft(8); left != 0 || restored.Export().TurnCallCount != s.Export().TurnCallCount {
		t.Fatalf("restored %d left, count %d", left, restored.Export().TurnCallCount)
	}
	// The person's next message starts a new allowance.
	must(t, s.CancelPending())
	must(t, s.BeginTurn("next", s.ToolSnapshot()))
	if left, _ := s.CallsLeft(8); left != 8 {
		t.Fatalf("a new request has %d", left)
	}
}

func TestACeremonyStepResumesAtTheLimitTwicePerStep(t *testing.T) {
	s := budgetSession(t)
	must(t, s.SetCeremony(CeremonyRun{Definition: "axlr_debug", Version: "2.0", Instance: "i", Step: "repair", Iteration: 1}))
	if _, ok, err := s.ResumeStepAtLimit(2); ok || err != nil {
		t.Fatalf("a streaming turn was resumed: %v", err)
	}
	// Spend the step's budget, then answer once more: the whole answer is
	// refused and the turn pauses.
	overrun := func(prefix string) {
		t.Helper()
		must(t, answerCalls(t, &s, 2, prefix+"a", 2))
		if err := s.CompleteAssistantWithin(completion(t, prefix+"0", prefix+"1", prefix+"2"), 2); err != ErrToolCallLimit {
			t.Fatalf("limit: %v", err)
		}
	}
	for want := 1; want <= 2; want++ {
		overrun(fmt.Sprintf("x%d-", want))
		resumes, ok, err := s.ResumeStepAtLimit(2)
		if !ok || err != nil || resumes != want || s.Status() != StatusStreaming {
			t.Fatalf("resume %d: %d %v %v %s", want, resumes, ok, err, s.Status())
		}
		if left, _ := s.CallsLeft(2); left != 2 {
			t.Fatalf("resume %d left %d calls", want, left)
		}
	}
	overrun("y")
	if resumes, ok, _ := s.ResumeStepAtLimit(2); ok || resumes != 2 || s.Status() != StatusInterrupted {
		t.Fatalf("third resume: %d %v %s", resumes, ok, s.Status())
	}
	// The next attempt of the step gets its own two.
	run, _ := s.Ceremony()
	run.Iteration = 2
	must(t, s.SetCeremony(run))
	if resumes, ok, err := s.ResumeStepAtLimit(2); !ok || err != nil || resumes != 1 {
		t.Fatalf("next attempt: %d %v %v", resumes, ok, err)
	}
	// A step that waits for the person is never resumed by the console.
	overrun("z")
	run, _ = s.Ceremony()
	run.Incident = &IncidentRun{Awaiting: "approval"}
	must(t, s.SetCeremony(run))
	if _, ok, _ := s.ResumeStepAtLimit(2); ok {
		t.Fatal("a step awaiting the person was resumed")
	}
}
