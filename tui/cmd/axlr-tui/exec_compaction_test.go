package main

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/adapters/storage"
	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// quarterCounter counts a token every four bytes.
type quarterCounter struct{}

func (quarterCounter) Count(text string) int { return (len(text) + 3) / 4 }

// Issue #311: a cut of a local model's request is a context.compacted line
// of --json, with the request it applies to, the bytes and tokens before
// and after and the results it shortened, and the receipt counts it.
func TestExecWritesEachCutOfTheContextAndTheReceiptCountsIt(t *testing.T) {
	const cap = 20000
	store, err := storage.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	session, _ := domain.NewSession("0123456789abcdef0123456789abcdef", domain.Workspace(t.TempDir()), "test/model")
	schema, _ := root.NewJSONObject([]byte(`{"type":"object"}`))
	id, _ := domain.NewLocalToolIdentity("exec")
	tools := []domain.AvailableTool{{Definition: root.ToolDefinition{Name: "read", Parameters: schema}, Identity: id}}
	if err := session.BeginTurn("Read the files", tools); err != nil {
		t.Fatal(err)
	}
	args, _ := root.NewJSONObject([]byte(`{}`))
	for i := 1; i <= 20; i++ {
		call := root.ToolCall{ID: root.ToolCallID(fmt.Sprintf("read-%02d", i)), Name: "read", Arguments: args}
		if err := session.CompleteAssistantWithin(root.CompletionResult{Message: root.Message{Role: root.RoleAssistant, ToolCalls: []root.ToolCall{call}}}, 100); err != nil {
			t.Fatal(err)
		}
		page := root.Text(strings.Repeat("const value = 42; ", 12<<10/18))
		if err := session.RecordToolOutcome(call.ID, domain.DecisionApprove, domain.ToolOutcome{Content: page}); err != nil {
			t.Fatal(err)
		}
	}
	if err := session.CompleteAssistantWithin(root.CompletionResult{Message: root.Message{Role: root.RoleAssistant, Content: "Read."}}, 100); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(context.Background(), session); err != nil {
		t.Fatal(err)
	}
	continued := application.ContinueTurnUseCase{
		Models: answerModel{}, Store: store, Usage: store, Receipts: store,
		Tokens: quarterCounter{}, Scale: &application.TokenScale{}, Cuts: &application.LocalContextCuts{},
		LocalModel: func(root.ModelID) bool { return true },
		ContextCap: func(root.ModelID) int { return cap },
	}
	var out, stderr bytes.Buffer
	_, code := execTurn(context.Background(), application.StartTurnUseCase{Catalog: noTools{}, Store: store, Continue: continued}, application.AgentTurnUseCase{Continue: continued}, store, session, "Which file was last?", nil, true, &out, &stderr)
	if code != execCompleted {
		t.Fatalf("code %d stderr %s", code, stderr.String())
	}
	lines := execLines(t, out.String())
	var cuts []execEvent
	for _, line := range lines {
		if line.Type == "context.compacted" {
			cuts = append(cuts, line)
		}
	}
	if len(cuts) != 1 || cuts[0].Compaction == nil || cuts[0].Session != string(session.ID()) {
		t.Fatalf("cuts %+v", cuts)
	}
	c := *cuts[0].Compaction
	if c.Request != 1 || c.BytesAfter >= c.BytesBefore || c.TokensAfter > cap || c.CapTokens != cap || c.ShortenedCount == 0 || len(c.Shortened) == 0 || c.Shortened[0].Call != "read-01" || c.Shortened[0].Tool != "read" || c.Checkpoint != nil {
		t.Fatalf("compaction %+v", c)
	}
	receipt := lines[len(lines)-2]
	if receipt.Type != "receipt" || receipt.Receipt == nil || receipt.Receipt.Compactions != 1 || len(receipt.Receipt.Requests) != 1 {
		t.Fatalf("receipt %+v", receipt.Receipt)
	}
}
