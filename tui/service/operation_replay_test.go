package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// While a turn runs, a request that would start another is answered at once:
// its own retry with the operation it started, another with
// operation_in_progress. On 25 December 2026 a retry waited 52 seconds for
// the turn to end.
func TestARunningTurnAnswersReplaysAndRefusalsAtOnce(t *testing.T) {
	model := untilCancelledModel{asked: make(chan struct{}, 1)}
	s, ts, client, _ := testServerWith(t, func(_ Config, deps *Dependencies) { deps.Start.Continue.Models = model })
	client.Timeout = eventually / 3
	id := newServiceSession(t, ts, client)
	url := ts.URL + "/v1/sessions/" + id
	turn := func(prompt, key string) (int, map[string]any) {
		return answerOf(t, apiRequest(t, client, "POST", url+"/turns", `{"prompt":"`+prompt+`","expected_revision":1}`, key))
	}
	status, first := turn("hi", "running-turn-key-0001")
	if status != 202 {
		t.Fatalf("%d %v", status, first)
	}
	<-model.asked
	if status, body := turn("hi", "running-turn-key-0001"); status != 202 || body["operation_id"] != first["operation_id"] {
		t.Errorf("replay: %d %v", status, body)
	}
	if status, body := turn("other", "running-turn-key-0001"); status != 409 || errorCode(body) != "idempotency_conflict" {
		t.Errorf("conflict: %d %v", status, body)
	}
	if status, body := turn("hi", "running-turn-key-0002"); status != 409 || errorCode(body) != "operation_in_progress" {
		t.Errorf("another turn: %d %v", status, body)
	}
	if status, body := answerOf(t, apiRequest(t, client, "POST", url+"/ceremony", `{"kind":"debug","brief":"b","expected_revision":1}`, "running-turn-key-0003")); status != 409 || errorCode(body) != "operation_in_progress" {
		t.Errorf("a ceremony: %d %v", status, body)
	}
	if status, body := answerOf(t, apiRequest(t, client, "POST", url+"/approvals/call-1", `{"decision":"approve","expected_revision":1}`, "running-turn-key-0004")); status != 409 || errorCode(body) != "operation_in_progress" {
		t.Errorf("an approval: %d %v", status, body)
	}
	// A stranger is refused without waiting, and without learning that a
	// turn runs.
	bobs := seedOwnedSession(t, s, "bob", "")
	lock := s.sessionLock(bobs)
	lock.Lock()
	defer lock.Unlock()
	s.registerOperation(bobs, func() {})
	if status, body := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/sessions/"+bobs+"/turns", `{"prompt":"hi","expected_revision":1}`, "strangers-turn-key-01")); status != 403 {
		t.Errorf("a stranger: %d %v", status, body)
	}
}

func TestARunningApprovalAnswersItsReplayAtOnce(t *testing.T) {
	model := &callingModel{tool: "local_exec", arguments: `{"program":"true"}`}
	gate := gatedTool{entered: make(chan struct{}), release: make(chan struct{})}
	s, ts, client, _ := testServerWith(t, func(_ Config, deps *Dependencies) {
		deps.Start.Continue.Models, deps.Resolve.Continue.Models = model, model
		deps.Resolve.Tools = gate
	})
	client.Timeout = eventually / 3
	id := startCallingTurn(t, client, ts.URL)
	journalUntil(t, s, id, "approval.required")
	session, err := s.sessions.Load(context.Background(), domainID(t, id))
	if err != nil {
		t.Fatal(err)
	}
	body := `{"decision":"approve","expected_revision":` + jsonNumber(session.Export().Revision) + `}`
	decide := func(key string) (int, map[string]any) {
		return answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/sessions/"+id+"/approvals/call-1", body, key))
	}
	_, first := decide("running-approval-0001")
	<-gate.entered
	if status, again := decide("running-approval-0001"); status != 202 || again["operation_id"] != first["operation_id"] {
		t.Errorf("replay: %d %v", status, again)
	}
	if status, other := decide("running-approval-0002"); status != 409 || errorCode(other) != "operation_in_progress" {
		t.Errorf("another decision: %d %v", status, other)
	}
	close(gate.release)
	journalUntil(t, s, id, "turn.completed")
}

// Many requests at once start one turn, whether they are retries of one or
// compete for the session.
func TestTurnsSentTogetherStartOne(t *testing.T) {
	for name, key := range map[string]func(int) string{
		"one key":  func(int) string { return "together-key-0000001" },
		"many":     func(i int) string { return fmt.Sprintf("together-key-%07d", i) },
		"in pairs": func(i int) string { return fmt.Sprintf("together-key-%07d", i/2) },
	} {
		t.Run(name, func(t *testing.T) {
			model := untilCancelledModel{asked: make(chan struct{}, 1)}
			s, ts, client, _ := testServerWith(t, func(_ Config, deps *Dependencies) { deps.Start.Continue.Models = model })
			id := newServiceSession(t, ts, client)
			var wg sync.WaitGroup
			var mu sync.Mutex
			operations := map[string]bool{}
			for i := range 16 {
				wg.Go(func() {
					request, _ := http.NewRequest("POST", ts.URL+"/v1/sessions/"+id+"/turns", strings.NewReader(`{"prompt":"hi","expected_revision":1}`))
					request.Header.Set("Content-Type", "application/json")
					request.Header.Set("Idempotency-Key", key(i))
					response, err := client.Do(request)
					if err != nil {
						t.Error(err)
						return
					}
					defer response.Body.Close()
					var body map[string]any
					_ = json.NewDecoder(response.Body).Decode(&body)
					if response.StatusCode == 202 {
						mu.Lock()
						operations[body["operation_id"].(string)] = true
						mu.Unlock()
					} else if errorCode(body) != "operation_in_progress" && errorCode(body) != "stale_revision" || name == "one key" {
						t.Errorf("%d %v", response.StatusCode, body)
					}
				})
			}
			wg.Wait()
			history, _, err := s.events.Read(id, 0)
			if err != nil || len(operations) != 1 || strings.Count(strings.Join(eventKinds(history), " "), "operation.accepted") != 1 {
				t.Fatalf("%v: %v %v", operations, eventKinds(history), err)
			}
		})
	}
}

// Cancelling a turn that already ended interrupted answers 202, as before,
// and leaves its one end alone. Until 25 December 2026 each cancellation gave
// the operation another turn.interrupted.
func TestCancellingAnInterruptedTurnAddsNoSecondEnd(t *testing.T) {
	model := untilCancelledModel{asked: make(chan struct{}, 1)}
	s, ts, client, _ := testServerWith(t, func(_ Config, deps *Dependencies) { deps.Start.Continue.Models = model })
	id := newServiceSession(t, ts, client)
	postTurn(t, s, ts, client, id, "cancelled-turn-key-01")
	<-model.asked
	cancel := func() map[string]any {
		t.Helper()
		session, err := s.sessions.Load(context.Background(), domainID(t, id))
		if err != nil {
			t.Fatal(err)
		}
		status, body := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/sessions/"+id+"/cancel", `{"expected_revision":`+jsonNumber(session.Export().Revision)+`}`, ""))
		if status != 202 {
			t.Fatalf("%d %v", status, body)
		}
		return body
	}
	cancel()
	journalUntil(t, s, id, "turn.interrupted")
	for range 2 {
		if body := cancel(); body["status"] != "interrupted" {
			t.Errorf("%v", body)
		}
	}
	history, _, err := s.events.Read(id, 0)
	if ends := terminalEvents(history); err != nil || len(ends) != 1 {
		t.Fatalf("%v %v", eventKinds(history), err)
	}
}

// A call left waiting by an interrupted turn is still cancelled, and the
// operation keeps its one end.
func TestCancellingWhatAnInterruptedTurnLeftWaiting(t *testing.T) {
	s, ts, client, _ := testServer(t)
	id := seedOwnedSession(t, s, "alice", "")
	session, err := s.sessions.Load(context.Background(), domainID(t, id))
	if err != nil {
		t.Fatal(err)
	}
	tools, err := s.deps.Catalog.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	args, _ := root.NewJSONObject([]byte(`{"program":"true"}`))
	if err := session.BeginTurn("run it", tools); err != nil {
		t.Fatal(err)
	}
	if err := session.CompleteAssistant(root.CompletionResult{Message: root.Message{Role: root.RoleAssistant, ToolCalls: []root.ToolCall{{ID: "call-1", Name: "local_exec", Arguments: args}}}}); err != nil {
		t.Fatal(err)
	}
	if err := session.PauseTurn(); err != nil {
		t.Fatal(err)
	}
	session.SetServiceMetadata("alice", 1, "operation-1")
	if err := s.sessions.Save(context.Background(), session); err != nil {
		t.Fatal(err)
	}
	if _, err := s.events.Append(id, "operation-1", "turn.interrupted", nil); err != nil {
		t.Fatal(err)
	}
	if status, body := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/sessions/"+id+"/cancel", `{"expected_revision":2}`, "")); status != 202 {
		t.Fatalf("%d %v", status, body)
	}
	left, err := s.sessions.Load(context.Background(), domainID(t, id))
	history, _, readErr := s.events.Read(id, 0)
	if err != nil || readErr != nil || len(left.Pending()) != 0 || left.Status() != domain.StatusInterrupted || len(terminalEvents(history)) != 1 {
		t.Fatalf("%v %v: %v %v", left.Pending(), eventKinds(history), err, readErr)
	}
}

// A session the service answered 201 for is there after a restart. Until 25
// December 2026 stopping the service discarded one not prompted yet, as the
// console discards its own.
func TestASessionNotPromptedYetSurvivesARestart(t *testing.T) {
	s, ts, client, _ := testServer(t)
	id := newServiceSession(t, ts, client)
	if err := s.base.Release(domainID(t, id)); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := NewServer(s.Config, Dependencies{})
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	session, err := restarted.sessions.Load(context.Background(), domainID(t, id))
	if err != nil || session.Status() != domain.StatusIdle || session.Export().Owner != "alice" || session.Export().Revision != 1 {
		t.Fatalf("%+v %v", session.Export(), err)
	}
}

// Asking for a session that does not exist leaves nothing of it: until 25
// December 2026 each unknown ID left a lock file, an open descriptor and a
// lock in memory.
func TestAnUnknownSessionLeavesNothingBehind(t *testing.T) {
	s, ts, client, _ := testServer(t)
	for range 5 {
		id, _ := newID()
		for _, request := range []struct{ method, path, body, key string }{
			{"GET", "", "", ""},
			{"GET", "/limits", "", ""},
			{"POST", "/turns", `{"prompt":"hi","expected_revision":1}`, "nobody-turn-key-0001"},
			{"POST", "/ceremony", `{"kind":"debug","brief":"b","expected_revision":1}`, "nobody-turn-key-0002"},
			{"POST", "/approvals/call-1", `{"decision":"deny","expected_revision":1}`, "nobody-turn-key-0003"},
			{"POST", "/budget-grants", `{"usd":1}`, "nobody-turn-key-0004"},
			{"POST", "/cancel", `{"expected_revision":1}`, ""},
			{"POST", "/close", `{"expected_revision":1}`, ""},
			{"POST", "/model", `{"model":"a/b","expected_revision":1}`, ""},
		} {
			status, body := answerOf(t, apiRequest(t, client, request.method, ts.URL+"/v1/sessions/"+id+request.path, request.body, request.key))
			if status != 404 && request.path != "/budget-grants" {
				t.Errorf("%s: %d %v", request.path, status, body)
			}
		}
	}
	for _, dir := range []string{"sessions", "events", "idempotency"} {
		left, err := os.ReadDir(s.Config.StateDir + "/" + dir)
		if err != nil || len(left) != 0 {
			t.Errorf("%s: %v %v", dir, left, err)
		}
	}
	if len(s.locks) != 0 {
		t.Errorf("%d locks in memory", len(s.locks))
	}
}

// The retry of a grant that failed never says it was granted. Until 25
// December 2026 it answered 200 with the limit as it was.
func TestARetriedGrantNeverClaimsWhatItDidNotGrant(t *testing.T) {
	s, ts, client, _ := testServerWith(t, func(_ Config, deps *Dependencies) { deps.Start.Continue.MaxSessionUSD = 1 })
	id := newServiceSession(t, ts, client)
	grant := func(key string) (int, map[string]any) {
		return answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/sessions/"+id+"/budget-grants", `{"usd":0.5}`, key))
	}
	_ = s.audit.Close()
	if status, body := grant("failed-grant-key-001"); status != 500 {
		t.Fatalf("%d %v", status, body)
	}
	reopenAudit(t, s)
	if status, body := grant("failed-grant-key-001"); status != 409 || errorCode(body) != "grant_incomplete" {
		t.Errorf("the retry: %d %v", status, body)
	}
	for range 2 {
		if status, body := grant("second-grant-key-001"); status != 200 || body["granted_usd"] != 0.5 {
			t.Errorf("a new key: %d %v", status, body)
		}
	}
}
