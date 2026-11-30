package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/underpass-ai/AXLR/tui/adapters/storage"
	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
)

type refusedPort struct{}

func (refusedPort) Judge(context.Context, application.JudgementQuestion) (application.JudgementVerdict, error) {
	return application.JudgementVerdict{}, &application.JudgeRefusal{Status: 402, Message: "TypeSafe refused: no API credits (HTTP 402)"}
}

// Issue #298: under --exec, a Jev that TypeSafe refused is in the result's
// warnings and on stderr, so a program knows no answer was checked.
func TestExecResultWarnsWhenJevWasRefused(t *testing.T) {
	guard := &application.GuardedJudgement{Port: refusedPort{}}
	_, _ = guard.Judge(context.Background(), application.JudgementQuestion{State: "x", Question: "y"})
	judge := &application.Judge{Port: guard, FinalCheck: true}
	store, err := storage.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	session, _ := domain.NewSession("0123456789abcdef0123456789abcdef", domain.Workspace(t.TempDir()), "test/model")
	continued := application.ContinueTurnUseCase{Models: answerModel{}, Store: store, Judge: judge}
	var out, stderr bytes.Buffer
	_, code := execTurn(withJudge(context.Background(), judge), application.StartTurnUseCase{Catalog: noTools{}, Store: store, Continue: continued}, application.AgentTurnUseCase{Continue: continued}, nil, session, "Say only: ok", nil, true, &out, &stderr)
	var line struct {
		Result struct {
			Status   string   `json:"status"`
			Warnings []string `json:"warnings"`
		} `json:"result"`
	}
	for _, raw := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if strings.Contains(raw, `"type":"result"`) {
			_ = json.Unmarshal([]byte(raw), &line)
		}
	}
	if code != execCompleted || line.Result.Status != "completed" || len(line.Result.Warnings) != 1 || !strings.Contains(line.Result.Warnings[0], "no API credits") || !strings.Contains(stderr.String(), "Jev is unavailable") {
		t.Fatalf("code %d result %+v stderr %s", code, line.Result, stderr.String())
	}
}
