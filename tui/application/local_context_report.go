package application

import (
	"context"
	"fmt"
	"strings"
	"time"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// MaxCompactionNamed bounds the results a cut's event and note name; the
// count says how many there were.
const MaxCompactionNamed = 20

// localCutNotePrefix starts the console's note about a cut. The "[AXLR"
// marks it as the console's, never the person's.
const localCutNotePrefix = "[AXLR] To fit the model's context"

// reportLocalCut describes the cut that made req of uncut, the request as
// projected, and adds the note that tells the model what it shortened.
// The note goes last, after the latest result: the messages before it are
// the ones the next requests send again, and a note among them would
// rewrite the prefix a local server keeps cached (issue #313). The next
// request does not repeat it; the excerpts keep saying they are excerpts.
// counted is req's count, and the returned count includes the note, which
// is left out when it would not fit cap. Before 19 December 2026 a cut
// told neither the program nor the model: the model saw a file cut short,
// guessed why and searched for it again (issue #311).
func (u ContinueTurnUseCase) reportLocalCut(ctx context.Context, session domain.Session, uncut, req root.CompletionRequest, uncutCount, counted, cap int, before, after domain.ContextProjection, fit localFit) (root.CompletionRequest, int, *domain.ContextCompaction) {
	compaction := &domain.ContextCompaction{
		Request:     u.nextRequestIndex(ctx, session),
		BytesBefore: ModelMessagesBytes(uncut.Messages[1:]), BytesAfter: ModelMessagesBytes(req.Messages[1:]),
		TokensBefore: u.Scale.Estimate(req.Model, uncutCount), TokensAfter: u.Scale.Estimate(req.Model, counted), Cap: cap,
		Folded: fit.Folded,
	}
	if after.DroppedMessages > before.DroppedMessages && after.CutIndex > 0 {
		compaction.CheckpointFrom, compaction.CheckpointUntil = after.CutIndex-after.DroppedMessages, after.CutIndex
	}
	// What a fold or a checkpoint took away is not shortened: it is gone.
	sent, unsent := toolResults(req.Messages), toolResults(uncut.Messages)
	for _, result := range fit.Shortened {
		if content, kept := sent[result.Call]; kept && content != unsent[result.Call] {
			compaction.ShortenedCount++
			if len(compaction.Shortened) < MaxCompactionNamed {
				compaction.Shortened = append(compaction.Shortened, result)
			}
		}
	}
	note := root.Message{Role: root.RoleUser, Content: root.Text(localCutNote(*compaction))}
	if noted := counted + messageTokens(u.Tokens, note); u.Scale.Estimate(req.Model, noted) <= cap {
		req.Messages = append(append([]root.Message(nil), req.Messages...), note)
		counted = noted
	}
	return req, counted, compaction
}

// nextRequestIndex is the index the receipt will give the session's next
// request: one more than the requests its journal started; 0 without a
// journal.
func (u ContinueTurnUseCase) nextRequestIndex(ctx context.Context, session domain.Session) int {
	if u.Receipts == nil {
		return 0
	}
	entries, err := u.Receipts.LoadReceipt(context.WithoutCancel(ctx), session.ID())
	if err != nil {
		return 0
	}
	started := 0
	for _, entry := range entries {
		if entry.Kind == domain.ReceiptRequestStarted {
			started++
		}
	}
	return started + 1
}

// toolResults maps each result of messages to its content.
func toolResults(messages []root.Message) map[root.ToolCallID]root.Text {
	results := map[root.ToolCallID]root.Text{}
	for _, message := range messages {
		if message.Role == root.RoleTool {
			results[message.ToolCallID] = message.Content
		}
	}
	return results
}

// localCutNote names what the cut shortened, folded or summarized.
func localCutNote(c domain.ContextCompaction) string {
	var b strings.Builder
	b.WriteString(localCutNotePrefix)
	b.WriteString(", this request shortened earlier messages; the session keeps them whole.")
	if c.ShortenedCount > 0 {
		fmt.Fprintf(&b, " %d tool result(s) are now excerpts of their start:", c.ShortenedCount)
		for i, result := range c.Shortened {
			if i > 0 {
				b.WriteString(",")
			}
			fmt.Fprintf(&b, " %s %s", result.Tool, result.Call)
		}
		if more := c.ShortenedCount - len(c.Shortened); more > 0 {
			fmt.Fprintf(&b, " and %d more", more)
		}
		b.WriteString(". Each excerpt says how to read the rest; do not guess what it left out.")
	}
	if c.CheckpointUntil > 0 {
		fmt.Fprintf(&b, " Messages %d–%d are summarized in a checkpoint.", c.CheckpointFrom, c.CheckpointUntil-1)
	}
	if c.Folded {
		b.WriteString(" The oldest steps of this turn are folded into one note.")
	}
	return b.String()
}

// sentLocalCut is told the request about to be sent: the session's cut
// moves to where it stopped and a new cut is journaled in the receipt.
func (u ContinueTurnUseCase) sentLocalCut(ctx context.Context, session domain.Session, fit localFit, compaction *domain.ContextCompaction) {
	u.Cuts.remember(session.ID(), fit.Until)
	if compaction != nil {
		u.recordReceipt(ctx, session, domain.ReceiptEntry{Kind: domain.ReceiptContextCompacted, At: time.Now()})
	}
}
