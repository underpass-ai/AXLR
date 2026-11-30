package application

import (
	"context"
	"strings"
	"testing"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// Issue #265: Jev answers at TypeSafe, so a session whose routing allows
// no remote provider is neither offered axlr_judge nor final-checked nor
// settled by Jev; with remote providers allowed, Jev works as before.
func TestJevStaysOffASessionKeptOnTheHost(t *testing.T) {
	for _, allowRemote := range []bool{false, true} {
		stub := &judgeStub{verdict: JudgementVerdict{Yes: yes(0.9)}}
		offered := false
		requests := 0
		u := agentWith(&Judge{Port: stub, Tool: true, FinalCheck: true}, func(_ context.Context, r root.CompletionRequest, _ func(root.Text) error) (root.CompletionResult, error) {
			requests++
			offered = offered || requestHasTool(r, HostJudgeName)
			if requests == 1 {
				return assistant("", call("r1", "read")), nil
			}
			return assistant("Done: the README's title is AXLR."), nil
		})
		u.Continue.Routing = gx10Facts
		u.Approval = approvesAll{}
		u.Tools = toolFunc(func(context.Context, domain.ToolIdentity, root.JSONValue) (domain.ToolOutcome, error) {
			return domain.ToolOutcome{Content: "# AXLR"}, nil
		})
		s := routedSession(t, domain.RoutingCost, allowRemote, "qwen-local", "anthropic/claude-haiku-5.5")
		if s.KeepsRequestsOnHost() == allowRemote {
			t.Fatalf("allow_remote_providers %v: KeepsRequestsOnHost %v", allowRemote, s.KeepsRequestsOnHost())
		}
		if err := u.Execute(context.Background(), &s, ignoreEvent); err != nil {
			t.Fatal(err)
		}
		asked := len(stub.questions) > 0
		if allowRemote != offered || allowRemote != asked {
			t.Fatalf("allow_remote_providers %v: axlr_judge offered %v, Jev asked %d times, %d requests", allowRemote, offered, len(stub.questions), requests)
		}
	}
}

// A call to axlr_judge that reaches a session kept on the host (one taken
// before the routing, or a model that calls it unoffered) is refused with
// why, and Jev is never asked.
func TestJudgeToolRefusesASessionKeptOnTheHost(t *testing.T) {
	stub := &judgeStub{verdict: JudgementVerdict{Yes: yes(0.9)}}
	s := routedSession(t, domain.RoutingCost, false, "qwen-local")
	outcome, err := (HostToolUseCase{Judge: stub}).Execute(context.Background(), s, domain.ToolIdentity{Kind: domain.ToolKindHost, LocalOperation: domain.HostOperationJudge}, mustObject(t, `{"state":"x","question":"Done?"}`))
	if err != nil || !outcome.IsError || !strings.Contains(string(outcome.Content), "routing allows no remote provider") || len(stub.questions) != 0 {
		t.Fatalf("outcome %+v err %v, Jev asked %d times", outcome, err, len(stub.questions))
	}
	if (&Judge{Port: stub, Tool: true}).toolPort(s) != nil {
		t.Fatal("the tool's port is handed to a session kept on the host")
	}
}

// Jev does not settle a session kept on the host, so the memory reminder
// stands in for it, as without Jev.
func TestJevDoesNotSettleASessionKeptOnTheHost(t *testing.T) {
	c, _, _, _ := sessionCeremonyFor(t, &fakeEngine{})
	c.Judge = &scriptedJudge{}
	local := routedSession(t, domain.RoutingCost, false, "qwen-local")
	remote := routedSession(t, domain.RoutingCost, true, "qwen-local")
	if c.settles(local) || !c.settles(remote) {
		t.Fatalf("settles local %v remote %v", c.settles(local), c.settles(remote))
	}
}
