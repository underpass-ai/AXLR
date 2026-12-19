package application

import (
	"context"
	"time"

	"github.com/underpass-ai/AXLR/tui/domain"
)

// JournaledJudgement is a JudgementPort that journals each call it makes
// in the receipt of the session it is made for (withJudgeReceipt), with
// how it ended and the cost its provider reported, so the receipt and the
// result count Jev's calls beside the model's requests: until 19 December
// 2026 a run through OpenRouter paid for Jev and nothing said how much
// (issue #318). It goes under GuardedJudgement, so a refusal the guard
// answers without a request is no call; a question too large to send is
// none either.
type JournaledJudgement struct {
	Port JudgementPort
}

var _ JudgementPort = JournaledJudgement{}

func (j JournaledJudgement) Judge(ctx context.Context, question JudgementQuestion) (JudgementVerdict, error) {
	journal, ok := ctx.Value(judgeReceiptKey{}).(judgeReceipt)
	if !ok || question.Validate() != nil {
		return j.Port.Judge(ctx, question)
	}
	started := time.Now()
	verdict, err := j.Port.Judge(ctx, question)
	entry := domain.ReceiptEntry{Kind: domain.ReceiptJudgementEnded, At: time.Now().UTC(), Status: requestStatus(err)}
	entry.Usage.Total = time.Since(started)
	if verdict.Cost != nil {
		entry.Usage.Cost, entry.Usage.CostKnown = *verdict.Cost, true
	}
	// A line that cannot be written loses one call of the receipt, never
	// the judgement.
	_ = journal.receipts.AppendReceipt(context.WithoutCancel(ctx), journal.session, entry)
	return verdict, err
}

type judgeReceiptKey struct{}

// judgeReceipt is where the Jev calls made under a context are journaled.
type judgeReceipt struct {
	receipts SessionReceiptPort
	session  domain.SessionID
}

// withJudgeReceipt hands the Jev calls made under ctx (the final check,
// axlr_judge, the settlement at the turn's end) the receipt of session;
// nil receipts keep none.
func withJudgeReceipt(ctx context.Context, receipts SessionReceiptPort, session domain.SessionID) context.Context {
	if receipts == nil {
		return ctx
	}
	return context.WithValue(ctx, judgeReceiptKey{}, judgeReceipt{receipts: receipts, session: session})
}
