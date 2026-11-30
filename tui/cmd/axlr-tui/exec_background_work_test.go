package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/adapters/storage"
	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
)

type plansRunning []string

func (p plansRunning) Unfinished() []string { return p }

type answerModel struct{}

func (answerModel) Stream(_ context.Context, _ root.CompletionRequest, _ func(root.Text) error) (root.CompletionResult, error) {
	return root.CompletionResult{Message: root.Message{Role: root.RoleAssistant, Content: "The plan is approved and handed to the worker sessions."}}, nil
}

type noTools struct{}

func (noTools) Snapshot(context.Context) ([]domain.AvailableTool, error) { return nil, nil }

// Issue #292: a run that leaves an approved plan to the console's
// background, which ends with --exec, does not say completed.
func TestExecDoesNotCompleteWhileItsPlanRunsInTheBackground(t *testing.T) {
	for name, tc := range map[string]struct {
		plans  plansRunning
		status string
		code   int
	}{
		"plan left to the background": {plansRunning{"add-sub-mul"}, "interrupted", execFailed},
		"no background work":          {nil, "completed", execCompleted},
	} {
		t.Run(name, func(t *testing.T) {
			store, err := storage.New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			session, err := domain.NewSession("0123456789abcdef0123456789abcdef", domain.Workspace(t.TempDir()), "test/model")
			if err != nil {
				t.Fatal(err)
			}
			continued := application.ContinueTurnUseCase{Models: answerModel{}, Store: store}
			start := application.StartTurnUseCase{Catalog: noTools{}, Store: store, Continue: continued}
			agent := application.AgentTurnUseCase{Continue: continued}
			var out, stderr bytes.Buffer
			_, code := execTurn(withBackgroundWork(context.Background(), tc.plans), start, agent, nil, session, "Continue the plan.", nil, true, &out, &stderr)
			var result struct {
				Result struct {
					Status string `json:"status"`
					Error  string `json:"error"`
				} `json:"result"`
			}
			for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
				if strings.Contains(line, `"type":"result"`) {
					_ = json.Unmarshal([]byte(line), &result)
				}
			}
			if code != tc.code || result.Result.Status != tc.status || (tc.plans != nil) != strings.Contains(result.Result.Error, "add-sub-mul") {
				t.Fatalf("code %d result %+v stderr %s", code, result.Result, stderr.String())
			}
		})
	}
}
