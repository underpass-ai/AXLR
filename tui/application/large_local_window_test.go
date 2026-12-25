package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/underpass-ai/AXLR/adapters/provider"
	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// reservedWindow is a local model's window with an output reserve, as the
// localmodels adapter applies it; the served window lowers it.
type reservedWindow struct {
	window  domain.ContextWindow
	reserve domain.OutputReserve
}

func (w *reservedWindow) ContextWindow(root.ModelID) domain.ContextWindow { return w.window }
func (w *reservedWindow) ContextBudget(root.ModelID) domain.ContextBudget {
	return domain.ContextBudgetForWindow(w.window)
}
func (w *reservedWindow) ObserveServedWindow(_ root.ModelID, tokens int) {
	w.window = min(w.window, domain.ContextWindow(tokens))
}
func (w *reservedWindow) ServedContextCap(_ root.ModelID, tokens int) int {
	return w.reserve.PromptCap(domain.ContextWindow(tokens))
}
func (w *reservedWindow) cap(root.ModelID) int { return w.reserve.PromptCap(w.window) }

// historySession has closed turns of 25,000 counted tokens each before its
// open one.
func historySession(t *testing.T, turns int) domain.Session {
	t.Helper()
	session := turnSession(t)
	for i := range turns {
		if err := session.BeginTurn(root.Text(fmt.Sprintf("question %d", i)), turnTools()); err != nil {
			t.Fatal(err)
		}
		if err := session.CompleteAssistant(assistant(root.Text(fmt.Sprintf("answer %d ", i) + strings.Repeat("word", 25_000)))); err != nil {
			t.Fatal(err)
		}
	}
	if err := session.BeginTurn("And now?", turnTools()); err != nil {
		t.Fatal(err)
	}
	return session
}

// Issue #323: a 1,048,576-token window with a 16,384-token reply and an
// 8,192-token margin takes a 900K prompt whole, and a longer one is cut.
func TestLargeLocalWindowKeepsWhatItsReserveAllows(t *testing.T) {
	reserve, err := domain.NewOutputReserve(1<<20, 16384, 8192)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		turns   int
		reserve domain.OutputReserve
		whole   bool
	}{
		{"900K fits", 36, reserve, true},
		{"900K is cut under the quarter kept without a reply limit", 36, domain.OutputReserve{}, false},
		{"past the reserve is cut", 42, reserve, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session := historySession(t, tc.turns)
			window := &reservedWindow{window: 1 << 20, reserve: tc.reserve}
			counter, trace, notices, sent := &byteCounter{}, &diagnosticCollector{}, 0, 0
			u := ContinueTurnUseCase{
				Store: &memoryStore{}, Successor: &successorStub{}, Tokens: counter, Windows: window, ContextCap: window.cap, Diagnostics: trace,
				LocalModel: func(root.ModelID) bool { return true },
				Models: streamFunc(func(_ context.Context, req root.CompletionRequest, _ func(root.Text) error) (root.CompletionResult, error) {
					sent = RequestTokens(counter, req.Messages[0], req.Tools, req.Messages[1:])
					return assistant("done"), nil
				}),
			}
			if err := u.Execute(context.Background(), &session, func(event Event) error {
				if event.Kind == EventContextCompacted {
					notices++
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if sent > window.cap("") || tc.whole != (notices == 0) || tc.whole && sent < 900_000 {
				t.Fatalf("sent %d tokens under a cap of %d with %d compactions", sent, window.cap(""), notices)
			}
			var projected DiagnosticEvent
			for _, event := range trace.events {
				if event.Stage == DiagnosticContextProjected {
					projected = event
				}
			}
			if projected.PromptBudgetTokens != window.cap("") || projected.ReservedTokens != 1<<20-window.cap("") {
				t.Fatalf("diagnostics say budget %d reserved %d", projected.PromptBudgetTokens, projected.ReservedTokens)
			}
		})
	}
}

// The retry after a refusal keeps the same reserve in the window the server
// says it serves.
func TestOverflowRetryKeepsTheReserveInTheServedWindow(t *testing.T) {
	reserve, err := domain.NewOutputReserve(1<<20, 16384, 8192)
	if err != nil {
		t.Fatal(err)
	}
	session, window := historySession(t, 12), &reservedWindow{window: 1 << 20, reserve: reserve}
	counter, attempts, sent := &byteCounter{}, 0, 0
	u := ContinueTurnUseCase{
		Store: &memoryStore{}, Tokens: counter, Windows: window, ContextCap: window.cap,
		LocalModel: func(root.ModelID) bool { return true },
		Models: streamFunc(func(_ context.Context, req root.CompletionRequest, _ func(root.Text) error) (root.CompletionResult, error) {
			attempts++
			sent = RequestTokens(counter, req.Messages[0], req.Tools, req.Messages[1:])
			if attempts == 1 {
				return root.CompletionResult{}, &provider.ProviderError{StatusCode: 400, Message: fmt.Sprintf("request (%d tokens) exceeds the available context size (131072 tokens), try increasing it", sent)}
			}
			return assistant("done"), nil
		}),
	}
	if err := u.Execute(context.Background(), &session, ignoreEvent); err != nil {
		t.Fatal(err)
	}
	if attempts != 2 || sent > 106_496 || window.cap("") != 106_496 {
		t.Fatalf("attempts=%d sent=%d cap=%d", attempts, sent, window.cap(""))
	}
}

// When the reply's own limit is what does not fit, a shorter prompt answers
// nothing: no retry.
func TestOverflowOfTheReplyLimitIsNotRetried(t *testing.T) {
	refused := &provider.ProviderError{StatusCode: 400, Message: "maximum context length is 32768 tokens and your request has 2000 input tokens (32000 > 32768 - 2000)."}
	if cap := localContextRetryCap(refused, 2000, 8192, func(int) int { return 8192 }); cap != 0 {
		t.Fatalf("retry cap %d", cap)
	}
	if cap := localContextRetryCap(errors.New("other"), 2000, 8192, func(int) int { return 8192 }); cap != 0 {
		t.Fatalf("retry cap %d for another error", cap)
	}
}
