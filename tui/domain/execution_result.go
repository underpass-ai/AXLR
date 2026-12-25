package domain

import (
	"context"
	"errors"
	"fmt"
	"strings"

	axlr "github.com/underpass-ai/AXLR/domain"
)

// ExecutionResult is what a control plane reads when an execution ends,
// without reading its events (the runtime contract, docs/runtime-contract.md):
// one execution is one session, plus the successors its context cap opened.
type ExecutionResult struct {
	Status ExecutionStatus
	// Session is the session the execution ended in; Sessions lists every
	// session it spanned, first to last.
	Session  SessionID
	Sessions []SessionID
	// Answer is the last assistant message, a console follow-up's reply
	// left out (executionAnswer); empty when the turn gave none.
	Answer axlr.Text
	// Pending is the call that waits for a decision when Status is
	// ExecutionNeedsDecision.
	Pending *axlr.ToolCall
	// Error says why the execution failed, was interrupted or exceeded its
	// budget.
	Error string
	Calls []ExecutionCall
	Usage ExecutionUsage
	// Artifacts are what the execution delivered with axlr_deliver, in the
	// sessions it spanned, in delivery order.
	Artifacts []ExecutionArtifact
	// Correlation repeats the execution's ids, nil without any.
	Correlation *ExecutionCorrelation
	// Warnings say what the run could not do as configured (Jev refused
	// by TypeSafe, issue #298).
	Warnings []string
	// Jev is what the execution's calls to Jev came to, beside the model's
	// Usage; the caller adds each session's journal with AddJev.
	Jev JevUsage
}

// NewExecutionResult reads how an execution ended from the session the loop
// left and the error it returned. The caller adds the usage of each
// session the execution spanned with AddUsage.
func NewExecutionResult(s Session, err error) ExecutionResult {
	state := s.Export()
	result := ExecutionResult{Session: state.ID, Sessions: []SessionID{state.ID}}
	for _, record := range state.Activity {
		result.Calls = append(result.Calls, executionCallOf(record))
	}
	result.Artifacts = SessionArtifacts(s)
	result.Answer = executionAnswer(state.Messages, bookkeepingTools(state.ToolSnapshot))
	if correlation, has := s.Correlation(); has {
		result.Correlation = &correlation
	}
	pending := s.Pending()
	switch {
	case s.BudgetStop() != nil && state.Status != StatusComplete:
		// The limit that ended the execution is read from the session, so
		// the service's result says the same as the command's.
		result.Status, result.Error = ExecutionBudgetExceeded, s.BudgetStop().Error()
		if len(pending) > 0 {
			call := pending[0].Call
			result.Pending = &call
		}
	case errors.As(err, new(*ToolFailureStreakError)):
		// The console stopped a model that kept repeating a failure: the
		// turn is interrupted, kept for a person, and the run failed.
		result.Status, result.Error = ExecutionFailed, err.Error()
	case err == nil && state.LastingFailure != "" && state.Status == StatusInterrupted:
		// Read from the session alone, as the service reads it: the turn
		// ended on a refusal a resume repeats (until 30 November 2026
		// GetSession said interrupted, issue #288).
		result.Status, result.Error = ExecutionFailed, state.LastingFailure
	case err != nil && !errors.Is(err, context.Canceled) && lastingFailure(err):
		// The provider refused the key, the credits or the request: a
		// resume fails the same way (until 30 November 2026 such a run
		// ended interrupted, issue #267).
		result.Status, result.Error = ExecutionFailed, err.Error()
	case err != nil && (errors.Is(err, context.Canceled) || state.Status == StatusInterrupted):
		result.Status, result.Error = ExecutionInterrupted, err.Error()
	case err != nil:
		result.Status, result.Error = ExecutionFailed, err.Error()
	case len(pending) > 0:
		call := pending[0].Call
		result.Status, result.Pending = ExecutionNeedsDecision, &call
	case state.Status == StatusInterrupted:
		result.Status = ExecutionInterrupted
	default:
		result.Status = ExecutionCompleted
	}
	return result
}

// AddUsage sums one session's ledger into the result's usage.
func (r *ExecutionResult) AddUsage(ledger UsageLedger) { r.Usage.Add(ledger) }

// AddJev counts the Jev calls of one session's receipt journal into the
// result.
func (r *ExecutionResult) AddJev(entries []ReceiptEntry) { r.Jev.Add(entries) }

// UncountedCost says that a usd budget cannot see part of what the
// execution consumed, because its provider reported no cost, as a local
// server or a ChatGPT subscription does not; "" when it can, or without
// such a budget. The usage must be in the result already.
func (r ExecutionResult) UncountedCost(s Session) string {
	account, has := s.Budget()
	uncounted := r.Usage.Requests - r.Usage.CostRequests
	if !has || account.Budget.USD() == 0 || uncounted <= 0 {
		return ""
	}
	return fmt.Sprintf("the usd budget did not count %d of %d model requests: their provider reported no cost; bound such a run with requests, tool_calls or seconds", uncounted, r.Usage.Requests)
}

// Spanned records that the execution went through session id before the
// one it ended in: a successor opened at the context cap. The last entry
// stays the session of the result.
func (r *ExecutionResult) Spanned(ids ...SessionID) {
	if len(ids) == 0 {
		return
	}
	r.Sessions = append(append([]SessionID(nil), ids...), r.Session)
}

// Delivered adds the artifacts of the sessions the execution went through
// before the one it ended in, first to last, ahead of its own: a later
// delivery of the same reference still replaces the earlier one.
func (r *ExecutionResult) Delivered(predecessors ...Session) {
	var artifacts []ExecutionArtifact
	for _, predecessor := range predecessors {
		for _, artifact := range SessionArtifacts(predecessor) {
			artifacts = withArtifact(artifacts, artifact)
		}
	}
	for _, artifact := range r.Artifacts {
		artifacts = withArtifact(artifacts, artifact)
	}
	r.Artifacts = artifacts
}

// executionAnswer is the execution's answer: the last assistant message,
// unless it replies to a console follow-up that did no work. A reply to
// the memory reminder is never the answer, and a reply to a Jev
// follow-up is only when the follow-up called a tool other than the
// session's bookkeeping; otherwise the answer is the one before the
// console's note. On 1 November 2026 an SRE
// bot's report was replaced three times by its one-sentence reply to
// those notes ("The answer is complete"), and the control plane recorded
// that sentence as the incident's diagnosis. On 25 December 2026
// gpt-6.2-sol titled its session in such a follow-up, and "I already said
// 1" replaced the answer. A turn that ended before the model wrote anything
// has no answer: until the same day it gave the one of the turn before.
func executionAnswer(messages []axlr.Message, bookkeeping map[axlr.ToolName]bool) axlr.Text {
	end := len(messages)
	for end > 0 {
		at := end - 1
		for at >= 0 && messages[at].Role != axlr.RoleUser {
			at--
		}
		var answer axlr.Text
		found, worked := false, false
		for i := end - 1; i > at; i-- {
			if messages[i].Role != axlr.RoleAssistant {
				continue
			}
			if !found {
				answer, found = messages[i].Content, true
			}
			for _, call := range messages[i].ToolCalls {
				worked = worked || !bookkeeping[call.Name]
			}
		}
		if at < 0 || !(MemoryNote(messages[at].Content) || JevNote(messages[at].Content) && !worked) {
			if found {
				return answer
			}
			if at < 0 || startsTurn(messages, at) {
				return ""
			}
		}
		end = at
	}
	return ""
}

// bookkeepingTools are the tools that keep the session's own records (its
// title and about, a memory): a call to one changes nothing an answer tells.
func bookkeepingTools(tools []AvailableTool) map[axlr.ToolName]bool {
	names := map[axlr.ToolName]bool{}
	for _, tool := range tools {
		if tool.Identity.Kind == ToolKindHost && (tool.Identity.LocalOperation == HostOperationSession || tool.Identity.LocalOperation == HostOperationRemember) {
			names[tool.Definition.Name] = true
		}
	}
	return names
}

// lasting is an error that says whether asking again fails the same way,
// as a provider's error does (adapters/provider ProviderError.Lasting).
type lasting interface{ Lasting() bool }

// LastingFailure reports an error, or one it wraps, that asking again
// will not fix.
func LastingFailure(err error) bool { return lastingFailure(err) }

// lastingFailure reports an error, or one it wraps, that asking again will
// not fix.
func lastingFailure(err error) bool {
	var failure lasting
	return errors.As(err, &failure) && failure.Lasting()
}

// startsTurn reports a person's prompt, not one of the console's notes nor
// a message steered in after a tool's result.
func startsTurn(messages []axlr.Message, at int) bool {
	return !strings.HasPrefix(string(messages[at].Content), "[AXLR") && (at == 0 || messages[at-1].Role != axlr.RoleTool)
}
