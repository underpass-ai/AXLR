package terminal

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// settledModel has two turns, each writing a file without axlr_remember,
// and the memory Jev settled for each, the second turn's after a console
// note (the memory reminder) that is no prompt of the person's.
func settledModel(t *testing.T) (AppModel, fakeFiles, *forgetStub) {
	t.Helper()
	s := navSession(t)
	schema, _ := root.NewJSONValue([]byte(`{"type":"object"}`))
	tools := []domain.AvailableTool{{Definition: root.ToolDefinition{Name: "local_write", Description: "write", Parameters: schema}, Identity: domain.ToolIdentity{Kind: domain.ToolKindLocal, LocalOperation: "write"}}}
	var prompts []int
	for i, file := range []string{"a.go", "b.go"} {
		if err := s.BeginTurn(root.Text("change "+file), tools); err != nil {
			t.Fatal(err)
		}
		prompts = append(prompts, len(s.Messages())-1)
		id := root.ToolCallID("w" + string(rune('1'+i)))
		write, _ := root.NewJSONValue([]byte(`{"path":"` + file + `","content":"x"}`))
		if err := s.CompleteAssistant(root.CompletionResult{Message: root.Message{Role: root.RoleAssistant, ToolCalls: []root.ToolCall{{ID: id, Name: "local_write", Arguments: write}}}}); err != nil {
			t.Fatal(err)
		}
		change := domain.FileChange{Path: root.RelativePath(file), Before: "one\n", After: "two\n"}
		if err := s.RecordToolOutcome(id, domain.DecisionApprove, domain.ToolOutcome{Content: "{}", Change: &change}); err != nil {
			t.Fatal(err)
		}
		if err := s.CompleteAssistant(root.CompletionResult{Message: root.Message{Role: root.RoleAssistant, Content: "done"}}); err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			if err := s.BeginTurn("[AXLR · memory] record what this turn settled", tools); err != nil {
				t.Fatal(err)
			}
			if err := s.CompleteAssistant(root.CompletionResult{Message: root.Message{Role: root.RoleAssistant, Content: "nothing to record"}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	instance := domain.SessionInstance{Instance: "axlr-session-x", Turns: 2, Settled: []domain.SettledMemory{{PromptIndex: prompts[0], Ref: "project:x:entry:success_path:a"}, {PromptIndex: prompts[1], Ref: "project:x:entry:success_path:b"}}}
	if err := s.SetInstance(instance); err != nil {
		t.Fatal(err)
	}
	m := navModel(t, &s)
	files := fakeFiles{"a.go": "two\n", "b.go": "two\n"}
	m.deps.Start = application.StartTurnUseCase{Store: m.deps.Store, Tools: files}
	forget := &forgetStub{}
	m.deps.MemoryForget = forget
	m = update(m, tea.WindowSizeMsg{Width: 120, Height: 30})
	return m, files, forget
}

// Issue #262: /undo offers to close the memory Jev settled for the turn it
// puts back, and only that turn's.
func TestUndoOffersToCloseTheMemoryJevSettled(t *testing.T) {
	m, files, forget := settledModel(t)
	defer m.zones.Close()
	m.Composer.Input.SetValue("/undo")
	m = update(m, ControlIntent("send"))
	if !strings.Contains(m.Status.Notice, "f restores and closes the memory it recorded") {
		t.Fatalf("notice %q", m.Status.Notice)
	}
	next, cmd := m.Update(typed('f'))
	m = drain(t, next.(AppModel), cmd)
	if files["b.go"] != "one\n" || files["a.go"] != "two\n" || len(forget.requests) != 1 || forget.requests[0].Ref != "project:x:entry:success_path:b" {
		t.Fatalf("files %v, forget %+v", files, forget.requests)
	}
}
