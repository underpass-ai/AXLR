package domain

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	axlr "github.com/underpass-ai/AXLR/domain"
)

// The result of a finished execution: the answer, every call with what
// became of it, and the usage of each session it spanned, summed.
func TestExecutionResultReadsAFinishedSession(t *testing.T) {
	s := session(t)
	must(t, s.BeginTurn("hello", catalog(t)))
	must(t, s.CompleteAssistant(completion(t, "one", "two", "three")))
	must(t, s.RecordToolOutcome("one", DecisionDeny, ToolOutcome{Content: "denied", IsError: true}))
	must(t, s.RecordToolOutcome("two", DecisionApprove, ToolOutcome{Content: "second", Uncertain: true}))
	must(t, s.RecordToolOutcome("three", DecisionAutoApprove, ToolOutcome{Content: "boom", IsError: true}))
	must(t, s.CompleteAssistant(axlr.CompletionResult{Message: axlr.Message{Role: axlr.RoleAssistant, Content: "final answer"}, FinishReason: "stop"}))
	result := NewExecutionResult(s, nil)
	if result.Status != ExecutionCompleted || result.Session != s.ID() || len(result.Sessions) != 1 || result.Answer != "final answer" || result.Pending != nil || result.Error != "" {
		t.Fatalf("%+v", result)
	}
	want := []ExecutionCall{
		{ID: "one", Tool: "read", Decision: DecisionDeny, Status: ExecutionCallDenied},
		{ID: "two", Tool: "read", Decision: DecisionApprove, Status: ExecutionCallUncertain},
		{ID: "three", Tool: "read", Decision: DecisionAutoApprove, Status: ExecutionCallFailed},
	}
	if len(result.Calls) != len(want) {
		t.Fatalf("calls %+v", result.Calls)
	}
	for i := range want {
		if result.Calls[i] != want[i] {
			t.Fatalf("call %d: %+v", i, result.Calls[i])
		}
	}
	first, second := UsageLedger{Requests: 2, PromptTokens: 100, CachedTokens: 10, CacheWriteTokens: 5, CompletionTokens: 20, ReasoningTokens: 8, Cost: 0.01, CostRequests: 2}, UsageLedger{Requests: 1, PromptTokens: 50, CompletionTokens: 5, Unmetered: 1}
	result.AddUsage(first)
	result.AddUsage(second)
	if result.Usage != (ExecutionUsage{Requests: 3, PromptTokens: 150, CachedTokens: 10, CacheWriteTokens: 5, CompletionTokens: 25, ReasoningTokens: 8, CostUSD: 0.01, CostRequests: 2, Unmetered: 1}) {
		t.Fatalf("usage %+v", result.Usage)
	}
	predecessor, _ := NewSessionID("fedcba9876543210fedcba9876543210")
	result.Spanned(predecessor)
	if len(result.Sessions) != 2 || result.Sessions[0] != predecessor || result.Sessions[1] != s.ID() {
		t.Fatalf("sessions %v", result.Sessions)
	}
}

// A console follow-up that only talks does not replace the answer: the
// reply to the memory reminder never does, and the reply to a Jev
// follow-up does only when the follow-up called a tool.
// A turn that ended before the model wrote anything has no answer: until 25
// December 2026 it gave the one of the turn before.
func TestAnInterruptedTurnDoesNotAnswerForTheOneBefore(t *testing.T) {
	s := session(t)
	must(t, s.BeginTurn("say APPLE", catalog(t)))
	must(t, s.CompleteAssistant(axlr.CompletionResult{Message: axlr.Message{Role: axlr.RoleAssistant, Content: "APPLE"}, FinishReason: "stop"}))
	must(t, s.BeginTurn("say PEAR", catalog(t)))
	if got := NewExecutionResult(s, nil).Answer; got != "" {
		t.Fatalf("answer %q", got)
	}
}

func TestExecutionResultKeepsTheAnswerOverConsoleFollowUps(t *testing.T) {
	say := func(text string) axlr.CompletionResult {
		return axlr.CompletionResult{Message: axlr.Message{Role: axlr.RoleAssistant, Content: axlr.Text(text)}, FinishReason: "stop"}
	}
	s := session(t)
	must(t, s.BeginTurn("diagnose the alert", catalog(t)))
	must(t, s.CompleteAssistant(completion(t, "one")))
	must(t, s.RecordToolOutcome("one", DecisionAutoApprove, ToolOutcome{Content: "pods"}))
	must(t, s.CompleteAssistant(say("CAUSE: the report")))
	must(t, s.BeginTurn(JevNotePrefix+" the check doubts it", catalog(t)))
	must(t, s.CompleteAssistant(say("The answer is complete.")))
	must(t, s.BeginTurn(MemoryReminderPrefix+" record it", catalog(t)))
	must(t, s.CompleteAssistant(say("Nothing to record.")))
	if got := NewExecutionResult(s, nil).Answer; got != "CAUSE: the report" {
		t.Fatalf("answer %q", got)
	}

	worked := session(t)
	must(t, worked.BeginTurn("diagnose the alert", catalog(t)))
	must(t, worked.CompleteAssistant(say("a first answer")))
	must(t, worked.BeginTurn(JevNotePrefix+" something is missing", catalog(t)))
	must(t, worked.CompleteAssistant(completion(t, "two")))
	must(t, worked.RecordToolOutcome("two", DecisionAutoApprove, ToolOutcome{Content: "events"}))
	must(t, worked.CompleteAssistant(say("the complete answer")))
	must(t, worked.BeginTurn(MemoryReminderPrefix+" record it", catalog(t)))
	must(t, worked.CompleteAssistant(completion(t, "three")))
	must(t, worked.RecordToolOutcome("three", DecisionAutoApprove, ToolOutcome{Content: "recorded"}))
	must(t, worked.CompleteAssistant(say("I recorded the fix.")))
	if got := NewExecutionResult(worked, nil).Answer; got != "the complete answer" {
		t.Fatalf("answer %q", got)
	}

	// A follow-up that only titled the session did no work: on 25 December
	// 2026 "I already said 1" replaced the answer "1".
	titled := session(t)
	titling, err := NewHostToolIdentity(HostOperationSession)
	must(t, err)
	tools := append(catalog(t), AvailableTool{Definition: axlr.ToolDefinition{Name: "axlr_session", Parameters: object(t)}, Identity: titling})
	must(t, titled.BeginTurn("say 1", tools))
	must(t, titled.CompleteAssistant(say("1")))
	must(t, titled.BeginTurn(JevNotePrefix+" the check doubts it", tools))
	title := completion(t, "title")
	title.Message.ToolCalls[0].Name = "axlr_session"
	must(t, titled.CompleteAssistant(title))
	must(t, titled.RecordToolOutcome("title", DecisionAutoApprove, ToolOutcome{Content: "titled"}))
	must(t, titled.CompleteAssistant(say("I already said 1.")))
	if got := NewExecutionResult(titled, nil).Answer; got != "1" {
		t.Fatalf("answer %q", got)
	}

	person := session(t)
	must(t, person.BeginTurn("first request", catalog(t)))
	must(t, person.CompleteAssistant(say("first answer")))
	must(t, person.BeginTurn("second request", catalog(t)))
	must(t, person.CompleteAssistant(say("second answer")))
	if got := NewExecutionResult(person, nil).Answer; got != "second answer" {
		t.Fatalf("answer %q", got)
	}
}

// A usd budget says what it could not count.
func TestExecutionResultNamesTheCostAUSDBudgetMissed(t *testing.T) {
	s := session(t)
	result := NewExecutionResult(s, nil)
	result.AddUsage(UsageLedger{Requests: 3, CostRequests: 1})
	if notice := result.UncountedCost(s); notice != "" {
		t.Fatalf("without a budget: %q", notice)
	}
	for usd, want := range map[float64]bool{0: false, 0.5: true} {
		budget, err := NewExecutionBudget(60, 0, 0, usd)
		must(t, err)
		must(t, s.SetBudget(budget, time.Now(), UsageLedger{}))
		if notice := result.UncountedCost(s); strings.Contains(notice, "did not count 2 of 3 model requests") != want {
			t.Fatalf("usd %v: %q", usd, notice)
		}
	}
	result.AddUsage(UsageLedger{Requests: 0, CostRequests: 2})
	if notice := result.UncountedCost(s); notice != "" {
		t.Fatalf("every request reported: %q", notice)
	}
}

// A pending call makes the result wait for a decision; a completed call
// with no outcome yet stays pending in the calls.
func TestExecutionResultWaitsForADecision(t *testing.T) {
	s := session(t)
	must(t, s.BeginTurn("hello", catalog(t)))
	must(t, s.CompleteAssistant(completion(t, "one")))
	result := NewExecutionResult(s, nil)
	if result.Status != ExecutionNeedsDecision || result.Pending == nil || result.Pending.ID != "one" || result.Pending.Name != "read" || result.Answer != "answer" {
		t.Fatalf("%+v", result)
	}
	if len(result.Calls) != 1 || result.Calls[0].Status != ExecutionCallPending {
		t.Fatalf("calls %+v", result.Calls)
	}
}

// An error fails the execution, unless it is a cancellation or the session
// was left interrupted: then the execution can be resumed.
func TestExecutionResultTellsInterruptedFromFailed(t *testing.T) {
	s := session(t)
	must(t, s.BeginTurn("hello", catalog(t)))
	if result := NewExecutionResult(s, errors.New("model unreachable")); result.Status != ExecutionFailed || result.Error != "model unreachable" {
		t.Fatalf("%+v", result)
	}
	if result := NewExecutionResult(s, context.Canceled); result.Status != ExecutionInterrupted || result.Error != context.Canceled.Error() {
		t.Fatalf("%+v", result)
	}
	must(t, s.PauseTurn())
	if result := NewExecutionResult(s, nil); result.Status != ExecutionInterrupted || result.Error != "" {
		t.Fatalf("%+v", result)
	}
	if result := NewExecutionResult(s, errors.New("stopped")); result.Status != ExecutionInterrupted || result.Error != "stopped" {
		t.Fatalf("%+v", result)
	}
}
