package application

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// growingTurn drives one turn as the agent's loop does on a local model:
// each request answers with one read, and its result, a page of pageBytes,
// joins the transcript before the next request. The server reports a
// prompt a few percent above the console's count, varying from request to
// request, so the learned factor moves as it does on a real server. It
// returns every request sent and the session.
func growingTurn(t *testing.T, cap, requests, pageBytes int) ([]root.CompletionRequest, domain.Session) {
	t.Helper()
	sent, session, _, _ := reportedTurn(t, cap, requests, pageBytes)
	return sent, session
}

// reportedTurn is growingTurn with the events the turn emitted and the
// receipt journal it wrote.
func reportedTurn(t *testing.T, cap, requests, pageBytes int) ([]root.CompletionRequest, domain.Session, []Event, *memoryReceipts) {
	t.Helper()
	receipts := &memoryReceipts{}
	var events []Event
	session := turnSession(t)
	if err := session.BeginTurn("Read every source file and list its constants", turnTools()); err != nil {
		t.Fatal(err)
	}
	counter := &byteCounter{}
	var sent []root.CompletionRequest
	useCase := ContinueTurnUseCase{
		Store: &memoryStore{}, Successor: &successorStub{}, Tokens: counter, TurnToolCalls: 256,
		Scale: &TokenScale{}, Cuts: &LocalContextCuts{}, Receipts: receipts,
		LocalModel: func(root.ModelID) bool { return true },
		ContextCap: func(root.ModelID) int { return cap },
		Windows:    windowsFunc(func(root.ModelID) domain.ContextWindow { return domain.ContextWindow(cap / 3 * 4) }),
		Models: streamFunc(func(_ context.Context, req root.CompletionRequest, _ func(root.Text) error) (root.CompletionResult, error) {
			tokens := RequestTokens(counter, req.Messages[0], req.Tools, req.Messages[1:])
			if tokens > cap {
				t.Fatalf("request %d sent %d tokens, the cap is %d", len(sent)+1, tokens, cap)
			}
			sent = append(sent, req)
			result := assistant("", call(root.ToolCallID(fmt.Sprintf("read-%03d", len(sent))), "read"))
			result.Usage = &root.TokenUsage{PromptTokens: tokens * (100 + []int{0, 3, 1, 4, 2}[len(sent)%5]) / 100}
			return result, nil
		}),
	}
	for i := 1; i <= requests; i++ {
		record := func(event Event) error { events = append(events, event); return nil }
		if err := useCase.Execute(context.Background(), &session, record); err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
		page := root.Text(fmt.Sprintf("file-%03d ", i) + strings.Repeat("const value = 42; ", pageBytes/18))
		if err := session.RecordToolOutcome(root.ToolCallID(fmt.Sprintf("read-%03d", i)), domain.DecisionApprove, domain.ToolOutcome{Content: page}); err != nil {
			t.Fatal(err)
		}
	}
	return sent, session, events, receipts
}

// withoutNote is a request's messages without the console's note at its
// tail, which only the request that cut carries.
func withoutNote(messages []root.Message) []root.Message {
	if n := len(messages); n > 0 && messages[n-1].Role == root.RoleUser && strings.HasPrefix(string(messages[n-1].Content), "[AXLR] To fit") {
		return messages[:n-1]
	}
	return messages
}

// firstDifference is the first index at which next does not repeat
// previous byte for byte, or len(previous) when it repeats all of it.
func firstDifference(previous, next []root.Message) int {
	for i, message := range previous {
		if i >= len(next) || !reflect.DeepEqual(message, next[i]) {
			return i
		}
	}
	return len(previous)
}

// shortenedUntil is the index after the last tool result the request sent
// shortened, against the transcript; 0 when it shortened none.
func shortenedUntil(req root.CompletionRequest, transcript []root.Message) int {
	until := 0
	for i, message := range req.Messages[1:] {
		if message.Role == root.RoleTool && i < len(transcript) && message.Content != transcript[i].Content {
			until = i + 2
		}
	}
	return until
}

// Issue #313: each cut cost about 46 s of first token on a local model, and
// two cuts came five requests apart. A cut now goes down to the low
// watermark, half the cap, and the next requests send it unchanged: only
// the new results follow it.
func TestLocalContextCutsOnceToTheLowWatermarkAndThenOnlyAppends(t *testing.T) {
	const cap, requests = 60000, 45
	sent, _ := growingTurn(t, cap, requests, 12<<10)
	counter := &byteCounter{}
	var cuts []int
	for k := 1; k < len(sent); k++ {
		previous, next := withoutNote(sent[k-1].Messages), sent[k].Messages
		if sent[k-1].Messages[0].Content != next[0].Content || fmt.Sprint(sent[k-1].Tools) != fmt.Sprint(sent[k].Tools) {
			t.Fatalf("request %d changed the guidance or the tools", k+1)
		}
		if firstDifference(previous, next) == len(previous) {
			continue
		}
		cuts = append(cuts, k)
		if tokens := RequestTokens(counter, next[0], sent[k].Tools, withoutNote(next)[1:]); tokens > cap/2 {
			t.Errorf("the cut of request %d stopped at %d tokens, above the low watermark %d", k+1, tokens, cap/2)
		}
	}
	if len(cuts) == 0 {
		t.Fatal("the turn outgrew the cap and nothing was cut")
	}
	for i := 1; i < len(cuts); i++ {
		if apart := cuts[i] - cuts[i-1]; apart < 6 {
			t.Errorf("cuts at requests %d and %d, %d apart", cuts[i-1]+1, cuts[i]+1, apart)
		}
	}
}

// Across a cut the request keeps, byte for byte, the guidance, the tools,
// the prompt and every message before the first result it shortens, and a
// later cut never rewrites what an earlier one sent: a local server reuses
// its prefix cache up to there.
func TestLocalContextCutKeepsThePrefixBeforeTheFirstShortenedResult(t *testing.T) {
	const cap, requests = 60000, 45
	sent, session := growingTurn(t, cap, requests, 12<<10)
	transcript := session.Messages()
	previousUntil := 0
	for k := 1; k < len(sent); k++ {
		previous, next := withoutNote(sent[k-1].Messages), sent[k].Messages
		differs := firstDifference(previous, next)
		if differs == len(previous) {
			continue
		}
		if differs < 2 {
			t.Fatalf("the cut of request %d rewrote the guidance or the prompt", k+1)
		}
		if next[differs].Role != root.RoleTool || next[differs].Content == transcript[differs-1].Content {
			t.Fatalf("the cut of request %d first differs at message %d, which it did not shorten", k+1, differs)
		}
		if differs < previousUntil {
			t.Fatalf("the cut of request %d rewrote message %d, before %d where the previous cut stopped", k+1, differs, previousUntil)
		}
		previousUntil = shortenedUntil(sent[k], transcript)
	}
	if previousUntil == 0 {
		t.Fatal("the turn outgrew the cap and nothing was cut")
	}
}

// A cut only moves forward, a nil memory remembers nothing, and past its
// bound the memory forgets a session rather than grow.
func TestLocalContextCutsRememberForwardAndStayBounded(t *testing.T) {
	var none *LocalContextCuts
	none.remember("a", 5)
	if none.at("a") != 0 {
		t.Fatal("a nil memory remembered a cut")
	}
	cuts := &LocalContextCuts{}
	cuts.remember("a", 9)
	cuts.remember("a", 4)
	cuts.remember("a", 0)
	if got := cuts.at("a"); got != 9 {
		t.Fatalf("cut at %d, want 9: a cut only moves forward", got)
	}
	for i := range localContextCutsKept + 10 {
		cuts.remember(domain.SessionID(fmt.Sprintf("s%04d", i)), 1)
	}
	if len(cuts.until) > localContextCutsKept {
		t.Fatalf("%d sessions remembered, bound %d", len(cuts.until), localContextCutsKept)
	}
}

// Issue #312: a session resumed with --session after its turn crossed the
// ceiling sent the whole earlier turn as a 7 KB checkpoint, and the model
// answered "I don't know" about the files it had read. The projection drops
// nothing under its 1 MiB ceiling: the local compaction's checkpoint did.
// The resumed turn now keeps the earlier turn's results, the oldest
// shortened and the latest whole, down to the low watermark.
func TestLocalContextResumedTurnKeepsTheLatestResultsOfTheTurnBefore(t *testing.T) {
	const cap, reads = 60000, 40
	session := turnSession(t)
	if err := session.BeginTurn("Read the 40 source files", turnTools()); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= reads; i++ {
		id := root.ToolCallID(fmt.Sprintf("read-%03d", i))
		if err := session.CompleteAssistantWithin(assistant("", call(id, "read")), 100); err != nil {
			t.Fatal(err)
		}
		page := root.Text(fmt.Sprintf("file-%03d ", i) + strings.Repeat("const value = 42; ", 12<<10/18))
		if err := session.RecordToolOutcome(id, domain.DecisionApprove, domain.ToolOutcome{Content: page}); err != nil {
			t.Fatal(err)
		}
	}
	if err := session.CompleteAssistantWithin(assistant("I read the 40 files."), 100); err != nil {
		t.Fatal(err)
	}
	question := root.Text("Without reading again: what does file-040 start with?")
	if err := session.BeginTurn(question, turnTools()); err != nil {
		t.Fatal(err)
	}
	windows := windowsFunc(func(root.ModelID) domain.ContextWindow { return domain.ContextWindow(cap / 3 * 4) })
	projector, err := NewModelContextProjector(cappedBudget(windows.ContextBudget("test/model")))
	if err != nil {
		t.Fatal(err)
	}
	if projection, err := projector.Project(session.Messages()); err != nil || projection.DroppedMessages != 0 {
		t.Fatalf("the projection itself dropped %d messages (%v): the case is not the local compaction's", projection.DroppedMessages, err)
	}
	counter := &byteCounter{}
	var sent *root.CompletionRequest
	useCase := ContinueTurnUseCase{
		Store: &memoryStore{}, Successor: &successorStub{}, Tokens: counter, TurnToolCalls: 100,
		Scale: &TokenScale{}, Cuts: &LocalContextCuts{},
		LocalModel: func(root.ModelID) bool { return true },
		ContextCap: func(root.ModelID) int { return cap },
		Windows:    windows,
		Models: streamFunc(func(_ context.Context, req root.CompletionRequest, _ func(root.Text) error) (root.CompletionResult, error) {
			sent = &req
			return assistant("It starts with file-040."), nil
		}),
	}
	if err := useCase.Execute(context.Background(), &session, ignoreEvent); err != nil || sent == nil {
		t.Fatalf("err=%v sent=%v", err, sent != nil)
	}
	var latest, checkpoint bool
	results := 0
	for _, message := range sent.Messages {
		text := string(message.Content)
		checkpoint = checkpoint || strings.Contains(text, "axlr_history_checkpoint")
		if message.Role == root.RoleTool {
			results++
			latest = latest || strings.HasPrefix(text, "file-040 const value")
		}
	}
	if checkpoint || !latest || results != reads {
		t.Fatalf("checkpoint=%v latest result whole=%v results=%d of %d", checkpoint, latest, results, reads)
	}
	if last := sent.Messages[len(sent.Messages)-1]; last.Content != question && !strings.HasPrefix(string(last.Content), "[AXLR] To fit") {
		t.Fatal("the resumed turn's prompt is not the request's latest message")
	}
	if tokens := RequestTokens(counter, sent.Messages[0], sent.Tools, sent.Messages[1:]); tokens > cap {
		t.Fatalf("sent %d tokens, the cap is %d", tokens, cap)
	}
}

// Issue #311: a cut was silent in --json; only the trace showed it, and the
// model, which saw a file cut short, searched for it again. Each cut is now
// one event with the request it applies to, the bytes and tokens before
// and after and the results it shortened, one line of the receipt
// journal, and a note at the request's tail that names those results.
// The requests that send the cut unchanged report nothing.
func TestLocalContextCutIsReportedWithWhatItShortened(t *testing.T) {
	const cap, requests = 60000, 45
	sent, _, events, receipts := reportedTurn(t, cap, requests, 12<<10)
	var cuts []int
	for k := 1; k < len(sent); k++ {
		if previous := withoutNote(sent[k-1].Messages); firstDifference(previous, sent[k].Messages) != len(previous) {
			cuts = append(cuts, k)
		}
	}
	var reported []domain.ContextCompaction
	for _, event := range events {
		if event.Kind == EventContextCompacted && event.Compaction != nil {
			reported = append(reported, *event.Compaction)
		}
	}
	if len(cuts) == 0 || len(reported) != len(cuts) {
		t.Fatalf("%d cuts, %d reported", len(cuts), len(reported))
	}
	journaled := 0
	for _, entry := range receipts.entries {
		if entry.Kind == domain.ReceiptContextCompacted {
			journaled++
		}
	}
	if journaled != len(cuts) {
		t.Fatalf("%d cuts, %d in the receipt journal", len(cuts), journaled)
	}
	for i, k := range cuts {
		c := reported[i]
		if c.Request != k+1 || c.BytesAfter >= c.BytesBefore || c.TokensAfter >= c.TokensBefore || c.TokensAfter > cap || c.Cap != cap {
			t.Fatalf("cut of request %d reported %+v", k+1, c)
		}
		if len(c.Shortened) == 0 || c.ShortenedCount < len(c.Shortened) || len(c.Shortened) > MaxCompactionNamed || c.Shortened[0].Tool != "read" {
			t.Fatalf("cut of request %d named %+v of %d", k+1, c.Shortened, c.ShortenedCount)
		}
		note := sent[k].Messages[len(sent[k].Messages)-1]
		if note.Role != root.RoleUser || !strings.HasPrefix(string(note.Content), "[AXLR] To fit") || !strings.Contains(string(note.Content), string(c.Shortened[0].Call)) {
			t.Fatalf("the cut request ends with %q", note.Content)
		}
		if k+1 < len(sent) && len(withoutNote(sent[k+1].Messages)) != len(sent[k+1].Messages) && !slices.Contains(cuts, k+1) {
			t.Fatalf("request %d repeats the note of the cut before it", k+2)
		}
	}
}

// The note names at most the bounded few results, says how many more, and
// names a checkpoint and a fold.
func TestLocalCutNoteNamesWhatTheCutDid(t *testing.T) {
	note := localCutNote(domain.ContextCompaction{
		Shortened:      []domain.CompactedResult{{Call: "read-1", Tool: "local_read"}, {Call: "grep-2", Tool: "local_grep"}},
		ShortenedCount: 5, CheckpointFrom: 1, CheckpointUntil: 40, Folded: true,
	})
	for _, want := range []string{localCutNotePrefix, "5 tool result(s)", "local_read read-1, local_grep grep-2 and 3 more", "Messages 1–39 are summarized in a checkpoint", "folded into one note"} {
		if !strings.Contains(note, want) {
			t.Fatalf("%q lacks %q", note, want)
		}
	}
	if bare := localCutNote(domain.ContextCompaction{}); strings.Contains(bare, "tool result") || strings.Contains(bare, "checkpoint") {
		t.Fatalf("%q", bare)
	}
}
