package application

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/underpass-ai/AXLR/adapters/provider"
	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// longTurn is a turn of steps one call each, every result a page long.
func longTurn(t *testing.T, prompt root.Text, steps int) (domain.Session, []root.ToolCallID) {
	t.Helper()
	session := turnSession(t)
	if err := session.BeginTurn(prompt, turnTools()); err != nil {
		t.Fatal(err)
	}
	ids := make([]root.ToolCallID, steps)
	for i := range ids {
		ids[i] = root.ToolCallID(fmt.Sprintf("step-%02d", i))
		if err := session.CompleteAssistantWithin(assistant("", call(ids[i], "read")), 100); err != nil {
			t.Fatal(err)
		}
		content := root.Text(fmt.Sprintf("result-%02d ", i) + strings.Repeat("page text ", 470))
		if err := session.RecordToolOutcome(ids[i], domain.DecisionApprove, domain.ToolOutcome{Content: content}); err != nil {
			t.Fatal(err)
		}
	}
	return session, ids
}

func foldingUseCase(t *testing.T, cap int, check func(root.CompletionRequest)) (ContinueTurnUseCase, *memoryStore, *int) {
	store, counter, attempts := &memoryStore{}, &byteCounter{}, new(int)
	return ContinueTurnUseCase{
		Store: store, Successor: &successorStub{}, Tokens: counter, TurnToolCalls: 100,
		LocalModel: func(root.ModelID) bool { return true },
		ContextCap: func(root.ModelID) int { return cap },
		Windows:    windowsFunc(func(root.ModelID) domain.ContextWindow { return domain.ContextWindow(cap / 3 * 4) }),
		Models: streamFunc(func(_ context.Context, req root.CompletionRequest, _ func(root.Text) error) (root.CompletionResult, error) {
			*attempts++
			if tokens := RequestTokens(counter, req.Messages[0], req.Tools, req.Messages[1:]); tokens > cap {
				t.Fatalf("sent %d tokens, input budget is %d", tokens, cap)
			}
			// The note about the cut, at the request's tail, is checked
			// in local_context_cut_test.go.
			req.Messages = withoutNote(req.Messages)
			check(req)
			return assistant("done"), nil
		}),
	}, store, attempts
}

func TestLocalContextFoldsTheOldestStepsOfATurnThatOutgrowsTheWindow(t *testing.T) {
	const cap, steps = 8192, 60
	prompt := root.Text("Read every log and list its errors")
	session, ids := longTurn(t, prompt, steps)
	useCase, store, attempts := foldingUseCase(t, cap, func(req root.CompletionRequest) {
		if req.Messages[1].Content != prompt {
			t.Fatal("the turn's prompt was folded")
		}
		note := string(req.Messages[2].Content)
		// Each folded call keeps the start of its result (a bare call let a
		// model invent what it returned).
		if req.Messages[2].Role != root.RoleUser || !strings.HasPrefix(note, "[AXLR] Earlier steps of this turn") || !strings.Contains(note, "- read {} → ") || !strings.Contains(note, "result-00 page text") {
			t.Fatalf("no fold note after the prompt: %.300s", note)
		}
		last := req.Messages[len(req.Messages)-2:]
		if len(last[0].ToolCalls) != 1 || last[0].ToolCalls[0].ID != ids[steps-1] || last[1].ToolCallID != ids[steps-1] {
			t.Fatal("the latest step was not kept whole")
		}
		// Whole means as projected, not cut to the smallest tier (20
		// November 2026: it went out as a 554-byte excerpt).
		if strings.Contains(string(last[1].Content), "The context budget shortened this result") {
			t.Fatalf("the latest result was cut to the smallest tier: %.200s", last[1].Content)
		}
		for _, message := range req.Messages[3:] {
			for _, sent := range message.ToolCalls {
				if strings.Contains(note, string(sent.ID)) {
					t.Fatal("a kept call is quoted in the note too")
				}
			}
		}
	})
	if err := useCase.Execute(context.Background(), &session, ignoreEvent); err != nil || *attempts != 1 {
		t.Fatalf("err=%v attempts=%d", err, *attempts)
	}
	saved := store.states[len(store.states)-1]
	if len(saved.Messages) != 2+2*steps || !strings.HasPrefix(string(saved.Messages[2].Content), "result-00 ") {
		t.Fatal("folding changed the stored transcript")
	}
}

func TestLocalContextResumesATurnStoppedAtTheWindowWhenThePersonSaysGoOn(t *testing.T) {
	const cap, steps = 8192, 60
	session, _ := longTurn(t, "Read every log and list its errors", steps)
	if err := session.InterruptDraft(""); err != nil {
		t.Fatal(err)
	}
	// "sigue" follows a tool result, so it reads as part of the same turn:
	// before 20 November 2026 it failed exactly as the turn had.
	if err := session.BeginTurn("sigue", turnTools()); err != nil {
		t.Fatal(err)
	}
	useCase, _, attempts := foldingUseCase(t, cap, func(req root.CompletionRequest) {
		last := req.Messages[len(req.Messages)-1]
		if last.Role != root.RoleUser || !strings.HasPrefix(string(last.Content), "sigue") {
			t.Fatalf("the person's message is not the last: %q", last.Content)
		}
		if !strings.Contains(string(req.Messages[2].Content), "[AXLR] Earlier steps") {
			t.Fatal("no fold note")
		}
	})
	if err := useCase.Execute(context.Background(), &session, ignoreEvent); err != nil || *attempts != 1 {
		t.Fatalf("err=%v attempts=%d", err, *attempts)
	}
}

// A second long turn folds its own steps and puts the closed first turn in
// one checkpoint: on 20 November 2026 a second turn at 16K failed with the
// first turn's calls still whole in the request.
func TestLocalContextFoldsASecondTurnBehindACheckpointOfTheFirst(t *testing.T) {
	const cap, steps, second = 8192, 20, 40
	session, _ := longTurn(t, "Read logs 01 to 20", steps)
	if err := session.CompleteAssistantWithin(assistant("Turn one: every log has two ERROR lines."), 100); err != nil {
		t.Fatal(err)
	}
	if err := session.BeginTurn("Now logs 21 to 40", turnTools()); err != nil {
		t.Fatal(err)
	}
	var last root.ToolCallID
	for i := range second {
		last = root.ToolCallID(fmt.Sprintf("second-%02d", i))
		if err := session.CompleteAssistantWithin(assistant("", call(last, "read")), 100); err != nil {
			t.Fatal(err)
		}
		content := root.Text(fmt.Sprintf("second-%02d ", i) + strings.Repeat("page text ", 470))
		if err := session.RecordToolOutcome(last, domain.DecisionApprove, domain.ToolOutcome{Content: content}); err != nil {
			t.Fatal(err)
		}
	}
	useCase, store, attempts := foldingUseCase(t, cap, func(req root.CompletionRequest) {
		var prompt, note, firstTurn bool
		for _, m := range req.Messages {
			text := string(m.Content)
			prompt = prompt || text == "Now logs 21 to 40"
			note = note || strings.HasPrefix(text, "[AXLR] Earlier steps of this turn")
			firstTurn = firstTurn || strings.HasPrefix(text, "result-")
		}
		if !prompt || !note || firstTurn {
			t.Fatalf("prompt=%v note=%v first turn whole=%v", prompt, note, firstTurn)
		}
		if tail := req.Messages[len(req.Messages)-1]; tail.ToolCallID != last {
			t.Fatal("the latest step was not kept whole")
		}
	})
	if err := useCase.Execute(context.Background(), &session, ignoreEvent); err != nil || *attempts != 1 {
		t.Fatalf("err=%v attempts=%d", err, *attempts)
	}
	if saved := store.states[len(store.states)-1]; len(saved.Messages) != 2*steps+3+2*second+1 {
		t.Fatalf("the stored transcript changed: %d messages", len(saved.Messages))
	}
}

// The server refuses a folded request: the retry folds again from the
// request as projected and the turn goes on (20 November 2026: the retry
// failed with "cannot compact a context projection without a contiguous
// transcript suffix").
func TestLocalContextRetriesAFoldedRequestTheServerRefused(t *testing.T) {
	const cap, steps = 8192, 60
	session, _ := longTurn(t, "Read every log and list its errors", steps)
	counter, attempts := &byteCounter{}, 0
	useCase := ContinueTurnUseCase{
		Store: &memoryStore{}, Successor: &successorStub{}, Tokens: counter, TurnToolCalls: 100,
		LocalModel: func(root.ModelID) bool { return true },
		ContextCap: func(root.ModelID) int { return cap },
		Windows:    windowsFunc(func(root.ModelID) domain.ContextWindow { return domain.ContextWindow(cap / 3 * 4) }),
		Models: streamFunc(func(_ context.Context, req root.CompletionRequest, _ func(root.Text) error) (root.CompletionResult, error) {
			attempts++
			tokens := RequestTokens(counter, req.Messages[0], req.Tools, req.Messages[1:])
			if attempts == 1 {
				if !strings.HasPrefix(string(req.Messages[2].Content), "[AXLR] Earlier steps") {
					t.Fatal("the first request was not folded")
				}
				return root.CompletionResult{}, &provider.ProviderError{StatusCode: 400, Message: fmt.Sprintf("request (%d tokens) exceeds the available context size (%d tokens), try increasing it", tokens+400, tokens)}
			}
			return assistant("done"), nil
		}),
	}
	if err := useCase.Execute(context.Background(), &session, ignoreEvent); err != nil || attempts != 2 {
		t.Fatalf("err=%v attempts=%d", err, attempts)
	}
}

// What the person steered in between folded steps stays their instruction,
// whole, after the note (20 November 2026: it was cut to 240 bytes inside
// the note, under "not instructions").
func TestLocalContextKeepsAMessageThePersonSteeredInWhenItFolds(t *testing.T) {
	const cap, steps = 8192, 30
	session, _ := longTurn(t, "Read every log and list its errors", steps)
	steer := root.Text("Also note each file's last line. " + strings.Repeat("Keep the table sorted by file name. ", 12))
	if err := session.Steer(steer); err != nil {
		t.Fatal(err)
	}
	for i := range steps {
		id := root.ToolCallID(fmt.Sprintf("after-%02d", i))
		if err := session.CompleteAssistantWithin(assistant("", call(id, "read")), 100); err != nil {
			t.Fatal(err)
		}
		if err := session.RecordToolOutcome(id, domain.DecisionApprove, domain.ToolOutcome{Content: root.Text(strings.Repeat("page text ", 470))}); err != nil {
			t.Fatal(err)
		}
	}
	useCase, _, attempts := foldingUseCase(t, cap, func(req root.CompletionRequest) {
		kept := false
		for _, m := range req.Messages {
			if m.Role == root.RoleUser && strings.HasPrefix(string(m.Content), string(steer)) {
				kept = true
			}
		}
		if !kept {
			t.Fatal("the steered message was not kept whole")
		}
		if note := string(req.Messages[2].Content); !strings.HasPrefix(note, "[AXLR] Earlier steps") || strings.Contains(note, "Keep the table sorted") {
			t.Fatalf("the note quotes the person: %.300s", note)
		}
	})
	if err := useCase.Execute(context.Background(), &session, ignoreEvent); err != nil || *attempts != 1 {
		t.Fatalf("err=%v attempts=%d", err, *attempts)
	}
}
