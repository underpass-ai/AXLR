package service

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/adapters/contract"
	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/compose"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// heldCatalog answers only when its caller gives up, which holds a turn
// before it begins.
type heldCatalog struct{ asked chan struct{} }

func (c heldCatalog) Snapshot(ctx context.Context) ([]domain.AvailableTool, error) {
	c.asked <- struct{}{}
	<-ctx.Done()
	return nil, ctx.Err()
}

// seedAnswered saves a session of alice's, with a turn that answered MANZANA
// when answered, and a budget of ten seconds spent an hour ago when spent.
func seedAnswered(t *testing.T, s *Server, answered, spent bool) string {
	t.Helper()
	id, _ := newID()
	session, err := domain.NewSession(domain.SessionID(id), domain.Workspace(s.Config.Workspace), "test/model")
	if err != nil {
		t.Fatal(err)
	}
	session.SetServiceMetadata("alice", 0, "operation-before")
	if spent {
		budget, err := contract.ParseExecutionBudget([]byte(`{"seconds":10}`))
		if err != nil {
			t.Fatal(err)
		}
		if err := session.SetBudget(budget, time.Now().Add(-time.Hour), domain.UsageLedger{}); err != nil {
			t.Fatal(err)
		}
	}
	if answered {
		if err := session.BeginTurn("di MANZANA", nil); err != nil {
			t.Fatal(err)
		}
		if err := session.CompleteAssistant(root.CompletionResult{Message: root.Message{Role: root.RoleAssistant, Content: "MANZANA"}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.sessions.Save(context.Background(), session); err != nil {
		t.Fatal(err)
	}
	return id
}

// A turn that stops before it begins ends in one turn.interrupted of its
// own. On 25 December 2026 a session asked for PERA with its seconds spent
// answered turn.completed with the MANZANA of the turn before, and an idle
// one ended with no event at all.
func TestATurnThatNeverBeganEndsInterruptedWithoutTheLastAnswer(t *testing.T) {
	for name, tc := range map[string]struct {
		answered, spent bool
		status, reason  string
	}{
		"budget spent, idle":      {false, true, "budget_exceeded", "seconds 10 reached"},
		"budget spent, completed": {true, true, "budget_exceeded", "seconds 10 reached"},
		"cancelled, idle":         {false, false, "interrupted", ""},
		"cancelled, completed":    {true, false, "interrupted", ""},
	} {
		t.Run(name, func(t *testing.T) {
			catalog := heldCatalog{asked: make(chan struct{}, 1)}
			s, ts, client, _ := testServerWith(t, func(_ Config, deps *Dependencies) {
				if !tc.spent {
					deps.Start.Catalog = catalog
				}
			})
			id := seedAnswered(t, s, tc.answered, tc.spent)
			postTurn(t, s, ts, client, id, "pera-turn-key-000001")
			if !tc.spent {
				<-catalog.asked
				if status, body := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/sessions/"+id+"/cancel", `{"expected_revision":1}`, "")); status != 202 {
					t.Fatalf("%d %v", status, body)
				}
			}
			deadline := time.Now().Add(eventually)
			for s.operating(id) && time.Now().Before(deadline) {
				time.Sleep(5 * time.Millisecond)
			}
			assertUnbegun(t, s, id, tc.status, tc.reason)
			// The session takes its next turn.
			if status, body := answerOf(t, apiRequest(t, client, "GET", ts.URL+"/v1/sessions/"+id, "", "")); status != 200 || body["pending"] != nil {
				t.Fatalf("%d %v", status, body)
			}
		})
	}
}

func assertUnbegun(t *testing.T, s *Server, id, status, reason string) {
	t.Helper()
	history, _, err := s.events.Read(id, 0)
	if err != nil {
		t.Fatal(err)
	}
	if ends := terminalEvents(history); len(ends) != 1 || ends[0] != "turn.interrupted" {
		t.Fatalf("%v", eventKinds(history))
	}
	var payload struct {
		Status string
		Result struct{ Status, Answer, Error string }
	}
	end := history[len(history)-1]
	if err := json.Unmarshal(end.Payload, &payload); err != nil || payload.Status != "interrupted" || payload.Result.Status != status || payload.Result.Answer != "" || !strings.HasSuffix(payload.Result.Error, reason) || (reason == "") != (payload.Result.Error == "") {
		t.Fatalf("%s %v", end.Payload, err)
	}
}

// A cancellation that comes before the turn reads its session is one too, not
// a storage failure.
func TestATurnCancelledBeforeItsFirstReadIsInterrupted(t *testing.T) {
	s, _, _, _ := testServer(t)
	id := seedAnswered(t, s, true, false)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.registerOperation(id, cancel)
	s.runTurn(ctx, id, "operation-now", "alice", "request", "di PERA", "")
	assertUnbegun(t, s, id, "interrupted", "")
}

// cappingModel answers its first turn, calls a command in the second and
// answers in the successor.
type cappingModel struct{ requests atomic.Int32 }

func (m *cappingModel) Stream(_ context.Context, _ root.CompletionRequest, emit func(root.Text) error) (root.CompletionResult, error) {
	if m.requests.Add(1) == 2 {
		args, _ := root.NewJSONObject([]byte(`{"program":"true"}`))
		return root.CompletionResult{Message: root.Message{Role: root.RoleAssistant, ToolCalls: []root.ToolCall{{ID: "call-1", Name: "local_exec", Arguments: args}}}}, nil
	}
	if err := emit("small"); err != nil {
		return root.CompletionResult{}, err
	}
	return root.CompletionResult{Message: root.Message{Role: root.RoleAssistant, Content: "small"}}, nil
}

type bigTool struct{}

func (bigTool) Execute(context.Context, domain.ToolIdentity, root.JSONValue) (domain.ToolOutcome, error) {
	return domain.ToolOutcome{Content: "BIG output"}, nil
}

// The cap reached by what an approved call returns continues in the
// successor, as the one a prompt reaches does. Until 25 December 2026 the
// client read operation.failed and the successor sat idle.
func TestACapReachedAfterAnApprovalContinuesInTheSuccessor(t *testing.T) {
	model := &cappingModel{}
	s, ts, client, _ := testServerWith(t, func(cfg Config, deps *Dependencies) {
		sessions, err := OpenSessions(cfg)
		if err != nil {
			t.Fatal(err)
		}
		deps.Sessions = sessions
		continuation := deps.Start.Continue
		continuation.Models = model
		continuation.Tokens, continuation.Scale = bigCounter{}, &application.TokenScale{}
		continuation.ContextCap = func(root.ModelID) int { return 500 }
		continuation.Successor = compose.Successors{Create: application.CreateSessionUseCase{Store: sessions.Store()}, Store: sessions.Store()}
		deps.Start.Continue, deps.Resolve.Continue = continuation, continuation
		deps.Start.Tools, deps.Resolve.Tools = bigTool{}, bigTool{}
	})
	id := newServiceSession(t, ts, client)
	postTurn(t, s, ts, client, id, "first-turn-key-0001")
	journalUntil(t, s, id, "turn.completed")
	postTurn(t, s, ts, client, id, "second-turn-key-0001")
	journalUntil(t, s, id, "approval.required")
	operation := approve(t, s, ts.URL, client, id, "capped-approval-0001", 202)["operation_id"]
	history := journalUntil(t, s, id, "session.continued", "operation.failed", "turn.completed", "turn.interrupted")
	end := history[len(history)-1]
	var payload struct {
		Successor string `json:"successor_id"`
		Operation string `json:"operation_id"`
	}
	if err := json.Unmarshal(end.Payload, &payload); err != nil || end.Type != "session.continued" || end.OperationID != operation || payload.Successor == "" {
		t.Fatalf("%v %s", eventKinds(history), end.Payload)
	}
	continued := journalUntil(t, s, payload.Successor, "turn.completed", "operation.failed")
	if last := continued[len(continued)-1]; last.Type != "turn.completed" || last.OperationID != payload.Operation {
		t.Fatalf("%v", eventKinds(continued))
	}
	// The operation ended there: a restart gives it no second end.
	before := len(journalUntil(t, s, id, "session.continued"))
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := NewServer(s.Config, Dependencies{})
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if after, _, err := restarted.events.Read(id, 0); err != nil || len(after) != before {
		t.Fatalf("a restart ended the capped operation again: %v %v", eventKinds(after), err)
	}
}
