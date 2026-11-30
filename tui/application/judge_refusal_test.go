package application

import (
	"context"
	"strings"
	"testing"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

type refusingJudge struct{ asked int }

func (j *refusingJudge) Judge(context.Context, JudgementQuestion) (JudgementVerdict, error) {
	j.asked++
	return JudgementVerdict{}, &JudgeRefusal{Status: 402, Message: "TypeSafe refused: no API credits (HTTP 402)"}
}

// Issue #298: once TypeSafe refuses the credits, the console says so once,
// after the turn, and asks Jev no more in that console.
func TestARefusedJevIsToldOnceAndAskedNoMore(t *testing.T) {
	port := &refusingJudge{}
	judge := &Judge{Port: &GuardedJudgement{Port: port}, FinalCheck: true}
	turns := 0
	turn := func(s *domain.Session) {
		t.Helper()
		turns++
		id := root.ToolCallID("r" + string(rune('0'+turns)))
		calls := 0
		u := agentWith(judge, func(context.Context, root.CompletionRequest, func(root.Text) error) (root.CompletionResult, error) {
			calls++
			if calls == 1 {
				return assistant("", call(id, "read")), nil
			}
			return assistant("Done."), nil
		})
		u.Approval = approvesAll{}
		u.Tools = toolFunc(func(context.Context, domain.ToolIdentity, root.JSONValue) (domain.ToolOutcome, error) {
			return domain.ToolOutcome{Content: "ok"}, nil
		})
		if err := s.BeginTurn("fix it", turnTools()); err != nil {
			t.Fatal(err)
		}
		if err := u.Execute(context.Background(), s, ignoreEvent); err != nil {
			t.Fatal(err)
		}
	}
	s := turnSession(t)
	turn(&s)
	lines := s.Export().ConsoleLines
	if port.asked != 1 || len(lines) != 1 || lines[0].Failure == nil || !strings.Contains(lines[0].Failure.Message, "no API credits") || judge.Refused() == nil {
		t.Fatalf("asked %d lines %+v", port.asked, lines)
	}
	turn(&s)
	if port.asked != 1 || len(s.Export().ConsoleLines) != 1 {
		t.Fatalf("asked %d lines %d after a second turn", port.asked, len(s.Export().ConsoleLines))
	}
}
