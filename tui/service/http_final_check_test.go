package service

import (
	"context"
	"testing"
	"time"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
	"github.com/underpass-ai/AXLR/tui/dto"
)

// Issue #315: the service journals how Jev's final check ended, a skip
// with its reason, as `axlr-tui --exec --json` writes it.
func TestTheServiceJournalsHowTheFinalCheckEnded(t *testing.T) {
	s, _, _, _ := testServerWith(t, nil)
	const id = "0123456789abcdef0123456789abcdef"
	for _, outcome := range []application.FinalCheckOutcome{
		{Status: application.FinalCheckSkipped, Reason: application.FinalCheckToolCallsSpent},
		{Status: application.FinalCheckFailed, Error: "OpenRouter HTTP 503"},
	} {
		if err := s.recordApplicationEvent(id, "op", "actor", "request", application.Event{Kind: application.EventFinalCheck, FinalCheck: &outcome}, nil); err != nil {
			t.Fatal(err)
		}
	}
	history, _, err := s.events.Read(id, 0)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, event := range history {
		if event.Type == "jev.final_check" {
			got = append(got, string(event.Payload))
		}
	}
	want := []string{`{"reason":"tool_calls_spent","status":"skipped"}`, `{"error":"OpenRouter HTTP 503","status":"failed"}`}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("jev.final_check events %q, want %q", got, want)
	}
}

// Issue #318: GetSession's result and receipt count the session's Jev
// calls from its receipt journal, as `--exec --json` does.
func TestTheServiceResultAndReceiptCountJevsCalls(t *testing.T) {
	s, _, _, _ := testServerWith(t, nil)
	session, err := domain.NewSession("0123456789abcdef0123456789abcdef", domain.Workspace(t.TempDir()), "test/model")
	if err != nil {
		t.Fatal(err)
	}
	if err := session.BeginTurn("hello", nil); err != nil {
		t.Fatal(err)
	}
	if err := session.CompleteAssistant(root.CompletionResult{Message: root.Message{Role: root.RoleAssistant, Content: "done"}}); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []domain.ReceiptEntry{
		{Kind: domain.ReceiptJudgementEnded, At: time.Now(), Status: domain.ReceiptRequestCompleted, Usage: domain.UsageSample{Cost: 0.25, CostKnown: true}},
		{Kind: domain.ReceiptJudgementEnded, At: time.Now(), Status: domain.ReceiptRequestFailed},
	} {
		if err := s.base.AppendReceipt(context.Background(), session.ID(), entry); err != nil {
			t.Fatal(err)
		}
	}
	result, receipt := s.executionResult(session, ""), s.executionReceipt(session)
	for name, got := range map[string]*dto.ExecutionJev{"result": result.Jev, "receipt": receipt.Jev} {
		if got == nil || got.Calls != 2 || got.Failed != 1 || got.CostCalls != 1 || got.CostUSD == nil || *got.CostUSD != 0.25 {
			t.Fatalf("%s jev %+v", name, got)
		}
	}
}
