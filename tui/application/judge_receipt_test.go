package application

import (
	"context"
	"errors"
	"testing"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// pricedJudge answers each question with the next of its verdicts.
type pricedJudge struct {
	answers []func() (JudgementVerdict, error)
	asked   int
}

func (j *pricedJudge) Judge(context.Context, JudgementQuestion) (JudgementVerdict, error) {
	answer := j.answers[min(j.asked, len(j.answers)-1)]
	j.asked++
	return answer()
}

func cost(dollars float64) *float64 { return &dollars }

// jevEntries are the Jev calls a journal holds.
func jevEntries(entries []domain.ReceiptEntry) []domain.ReceiptEntry {
	var jev []domain.ReceiptEntry
	for _, entry := range entries {
		if entry.Kind == domain.ReceiptJudgementEnded {
			jev = append(jev, entry)
		}
	}
	return jev
}

// Issue #318: every Jev call a turn makes, axlr_judge's and the final
// check's, is journaled in the session's receipt with how it ended and the
// cost its provider reported; a call that failed after the provider
// answered keeps its cost.
func TestJevCallsAreJournaledInTheReceipt(t *testing.T) {
	jev := &pricedJudge{answers: []func() (JudgementVerdict, error){
		func() (JudgementVerdict, error) {
			return JudgementVerdict{Model: "jev-1.14", Yes: yes(0.6), Cost: cost(0.0001)}, nil
		},
		func() (JudgementVerdict, error) {
			return JudgementVerdict{Cost: cost(0.0002)}, errors.New("TypeSafe returned an invalid yes/no answer")
		},
	}}
	receipts := &memoryReceipts{}
	calls := 0
	u := agentWith(&Judge{Port: &GuardedJudgement{Port: JournaledJudgement{Port: jev}}, Tool: true, FinalCheck: true}, func(context.Context, root.CompletionRequest, func(root.Text) error) (root.CompletionResult, error) {
		calls++
		if calls == 1 {
			return assistant("", judgeCall("j1", `{"state":"two fixes","question":"Is the first one right?"}`)), nil
		}
		return assistant("done"), nil
	})
	u.Continue.Receipts = receipts
	s := turnSession(t)
	if err := s.BeginTurn("fix it", turnTools()); err != nil {
		t.Fatal(err)
	}
	if err := u.Execute(context.Background(), &s, ignoreEvent); err != nil {
		t.Fatal(err)
	}
	got := jevEntries(receipts.entries)
	if jev.asked != 2 || len(got) != 2 {
		t.Fatalf("Jev asked %d times, journaled %+v", jev.asked, got)
	}
	if got[0].Status != domain.ReceiptRequestCompleted || !got[0].Usage.CostKnown || got[0].Usage.Cost != 0.0001 || got[0].At.IsZero() {
		t.Fatalf("axlr_judge's call %+v", got[0])
	}
	if got[1].Status != domain.ReceiptRequestFailed || !got[1].Usage.CostKnown || got[1].Usage.Cost != 0.0002 {
		t.Fatalf("the final check's call %+v", got[1])
	}
	var usage domain.JevUsage
	usage.Add(receipts.entries)
	if usage.Calls != 2 || usage.Failed != 1 || usage.CostCalls != 2 {
		t.Fatalf("usage %+v", usage)
	}
}

// A refusal the guard answers without asking is no call, and a question
// that never left (too large to send) is none either; outside a turn,
// with no session to journal for, nothing is journaled.
func TestOnlyJevCallsThatWereMadeAreJournaled(t *testing.T) {
	receipts := &memoryReceipts{}
	ctx := withJudgeReceipt(context.Background(), receipts, "0123456789abcdef0123456789abcdef")
	guard := &GuardedJudgement{Port: JournaledJudgement{Port: &refusingJudge{}}}
	question := JudgementQuestion{State: "s", Question: "q?"}
	for range 3 {
		_, _ = guard.Judge(ctx, question)
	}
	if got := jevEntries(receipts.entries); len(got) != 1 || got[0].Status != domain.ReceiptRequestFailed || got[0].Usage.CostKnown {
		t.Fatalf("a refused Jev journaled %+v", got)
	}
	plain := JournaledJudgement{Port: &judgeStub{verdict: JudgementVerdict{Yes: yes(0.5)}}}
	_, _ = plain.Judge(ctx, JudgementQuestion{State: "s"})
	_, _ = plain.Judge(context.Background(), question)
	if got := jevEntries(receipts.entries); len(got) != 1 {
		t.Fatalf("an invalid question or a call outside a turn was journaled: %+v", got)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, _ = JournaledJudgement{Port: &judgeStub{err: context.Canceled}}.Judge(cancelled, question)
	if got := jevEntries(receipts.entries); len(got) != 2 || got[1].Status != domain.ReceiptRequestCancelled {
		t.Fatalf("a cancelled call %+v", got)
	}
}
