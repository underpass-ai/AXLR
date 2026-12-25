package terminal

import (
	"encoding/json"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// proposalModel shows the card of a write that follows a refused one.
func proposalModel(t *testing.T, before, after map[string]string, corrected bool) AppModel {
	t.Helper()
	s := navSession(t)
	schema, _ := root.NewJSONValue([]byte(`{"type":"object"}`))
	if err := s.BeginTurn("write", []domain.AvailableTool{{Definition: root.ToolDefinition{Name: "local_write", Description: "write", Parameters: schema}, Identity: domain.ToolIdentity{Kind: domain.ToolKindLocal, LocalOperation: "write"}}}); err != nil {
		t.Fatal(err)
	}
	ask := func(call root.ToolCall) {
		if err := s.CompleteAssistant(root.CompletionResult{Message: root.Message{Role: root.RoleAssistant, ToolCalls: []root.ToolCall{call}}}); err != nil {
			t.Fatal(err)
		}
	}
	write := func(id string, fields map[string]string) root.ToolCall {
		encoded, _ := json.Marshal(fields)
		arguments, err := root.NewJSONObject(encoded)
		if err != nil {
			t.Fatal(err)
		}
		return root.ToolCall{ID: root.ToolCallID(id), Name: "local_write", Arguments: arguments}
	}
	ask(write("one", before))
	if err := s.RecordToolOutcome("one", domain.DecisionDeny, domain.ToolOutcome{Content: root.Text("invalid" + domain.CorrectionHint("one")), IsError: true}); err != nil {
		t.Fatal(err)
	}
	call := write("two", after)
	if corrected {
		arguments, _ := root.NewJSONObject([]byte(`{"call_id":"one","set":{"mode":"create"}}`))
		var err error
		if call, err = s.CorrectCall(root.ToolCall{ID: "two", Name: domain.CorrectCallToolName, Arguments: arguments}); err != nil {
			t.Fatal(err)
		}
	}
	ask(call)
	m := navModel(t, &s)
	m.syncApproval()
	return m
}

// A model whose write was refused for its mode sent another, smaller page
// with it, and the card of a new file showed nothing of it (issue #326).
func TestTheCardSaysHowAWriteDiffersFromTheRefusedOne(t *testing.T) {
	before := map[string]string{"path": "a.html", "content": "título\nuno\ndos\ntres\n"}
	after := map[string]string{"path": "a.html", "mode": "create", "content": "título\nuno"}
	m := proposalModel(t, before, after, false)
	text := m.Approval.Details.Text()
	for _, want := range []string{"4 → 2 lines, 21 → 11 bytes", "a.html · create"} {
		if !strings.Contains(text, want) {
			t.Fatalf("the card lacks %q:\n%s", want, text)
		}
	}
	if !strings.Contains(strings.Join(m.approvalKeyRows(), "\n"), m.Theme.T("approval.hintProposal")) {
		t.Fatal("the card does not offer the comparison")
	}
	m = update(m, tea.KeyPressMsg{Code: 'p', Text: "p"})
	diff := m.Approval.Details.Text()
	for _, want := range []string{"against the refused proposal", "not the file on disk", "- dos", "- tres"} {
		if !strings.Contains(diff, want) {
			t.Fatalf("the comparison lacks %q:\n%s", want, diff)
		}
	}
	if len(m.deps.Session.Pending()) != 1 || m.Busy || !strings.Contains(strings.Join(m.approvalKeyRows(), "\n"), m.Theme.T("approval.hintApprove")) {
		t.Fatal("comparing decided the call or took its keys")
	}
	m = update(m, ControlIntent("compare-proposal"))
	if m.Approval.Details.Text() != text {
		t.Fatalf("P does not go back to the call:\n%s", m.Approval.Details.Text())
	}
}

func TestTheCardComparesOnlyWithTheSameFilesRefusedContent(t *testing.T) {
	content := map[string]string{"path": "a.html", "mode": "create", "content": "ñ\n"}
	for name, tc := range map[string]struct {
		before map[string]string
		want   string
	}{
		"same content":    {map[string]string{"path": "a.html", "content": "ñ\n"}, "same content as the proposal refused"},
		"another path":    {map[string]string{"path": "b.html", "content": "x"}, ""},
		"without content": {map[string]string{"path": "a.html"}, ""},
		"past the diff":   {map[string]string{"path": "a.html", "content": strings.Repeat("line\n", domain.MaxChangePreviewLines+1)}, "→ 1 lines"},
	} {
		t.Run(name, func(t *testing.T) {
			m := proposalModel(t, tc.before, content, false)
			text := m.Approval.Details.Text()
			if tc.want == "" && strings.Contains(text, "refused") || !strings.Contains(text, tc.want) {
				t.Fatalf("want %q in:\n%s", tc.want, text)
			}
			if m.Approval.proposal.offered() {
				t.Fatal("a comparison with nothing to show is offered")
			}
			if after := update(m, tea.KeyPressMsg{Code: 'p', Text: "p"}); after.Approval.Details.Text() != text {
				t.Fatal("P changed the card")
			}
		})
	}
}

func TestTheCardSaysWhatACorrectionChanged(t *testing.T) {
	refused := map[string]string{"path": "a.html", "content": strings.Repeat("line\n", 200)}
	m := proposalModel(t, refused, refused, true)
	text := m.Approval.Details.Text()
	if !strings.Contains(text, "corrected only: mode") || !strings.Contains(text, "a.html · create") || m.Approval.proposal.offered() {
		t.Fatalf("card:\n%s", text)
	}
}

// Correcting arguments is told apart from writing the file again and from
// running the call.
func TestTheStatusSaysArgumentsAreBeingCorrected(t *testing.T) {
	for locale, want := range map[Locale]string{English: "Correcting a call's arguments", Spanish: "Corrigiendo los argumentos"} {
		bar := StatusBar{Locale: locale, Waiting: true, Phase: domain.ProviderToolCall, PreparingTool: string(domain.CorrectCallToolName), PreparingBytes: 40}
		if view := bar.View(200); !strings.Contains(view, want) {
			t.Fatalf("%s", view)
		}
	}
}
