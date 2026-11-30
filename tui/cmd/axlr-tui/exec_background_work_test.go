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

// plansRunning is a fake plan runner: the plans still running, the ones
// it started and their records.
type plansRunning struct {
	unfinished, started []string
	records             []domain.PlanRecord
}

func (p plansRunning) Unfinished() []string { return p.unfinished }
func (p plansRunning) Started() []string    { return p.started }
func (p plansRunning) Records(context.Context) ([]domain.PlanRecord, error) {
	return p.records, nil
}

type answerModel struct{}

func (answerModel) Stream(_ context.Context, _ root.CompletionRequest, _ func(root.Text) error) (root.CompletionResult, error) {
	return root.CompletionResult{Message: root.Message{Role: root.RoleAssistant, Content: "The plan is approved and handed to the worker sessions."}}, nil
}

type noTools struct{}

func (noTools) Snapshot(context.Context) ([]domain.AvailableTool, error) { return nil, nil }

// Issue #292: a run that leaves an approved plan to the console's
// background, which ends with --exec, does not say completed.
func TestExecDoesNotCompleteWhileItsPlanRunsInTheBackground(t *testing.T) {
	partial := domain.PlanRecord{ID: "add-sub-mul", Status: domain.PlanPartial, Tasks: []domain.PlanTask{{ID: "add-eg-negate", Status: domain.TaskBlocked, Reason: "start: read .git: read requires a regular file"}, {ID: "write-test", Status: domain.TaskSkipped, Reason: "depends on add-eg-negate"}}}
	done := domain.PlanRecord{ID: "add-sub-mul", Status: domain.PlanDone}
	for name, tc := range map[string]struct {
		plans  plansRunning
		status string
		code   int
		says   string
	}{
		"plan left to the background": {plansRunning{unfinished: []string{"add-sub-mul"}, started: []string{"add-sub-mul"}}, "interrupted", execFailed, "add-sub-mul is approved"},
		// Issue #292, reopened: the plan ended partial before the result.
		"plan ended partial": {plansRunning{started: []string{"add-sub-mul"}, records: []domain.PlanRecord{partial}}, "failed", execFailed, "plan add-sub-mul ended partial: add-eg-negate blocked (start: read .git"},
		"plan done":          {plansRunning{started: []string{"add-sub-mul"}, records: []domain.PlanRecord{done}}, "completed", execCompleted, ""},
		"no background work": {plansRunning{}, "completed", execCompleted, ""},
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
			if code != tc.code || result.Result.Status != tc.status || !strings.Contains(result.Result.Error, tc.says) || (tc.says == "") != (result.Result.Error == "") {
				t.Fatalf("code %d result %+v stderr %s", code, result.Result, stderr.String())
			}
		})
	}
}
