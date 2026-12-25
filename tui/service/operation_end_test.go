package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// doubtingJudge doubts every answer.
type doubtingJudge struct{}

func (doubtingJudge) Judge(context.Context, application.JudgementQuestion) (application.JudgementVerdict, error) {
	yes := 0.1
	return application.JudgementVerdict{Yes: &yes}, nil
}

// untilCancelledModel answers nothing until its request is cancelled.
type untilCancelledModel struct{ asked chan struct{} }

func (m untilCancelledModel) Stream(ctx context.Context, _ root.CompletionRequest, _ func(root.Text) error) (root.CompletionResult, error) {
	select {
	case m.asked <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return root.CompletionResult{}, ctx.Err()
}

func newServiceSession(t *testing.T, ts *httptest.Server, client *http.Client) string {
	t.Helper()
	response := apiRequest(t, client, "POST", ts.URL+"/v1/sessions", `{"model":"test/model"}`, "")
	defer response.Body.Close()
	var created struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(response.Body).Decode(&created); err != nil || created.ID == "" {
		t.Fatalf("create: %d %v", response.StatusCode, err)
	}
	return created.ID
}

func postTurn(t *testing.T, s *Server, ts *httptest.Server, client *http.Client, id, key string) {
	t.Helper()
	session, err := s.sessions.Load(context.Background(), domainID(t, id))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"prompt": "hi", "expected_revision": session.Export().Revision})
	response := apiRequest(t, client, "POST", ts.URL+"/v1/sessions/"+id+"/turns", string(body), key)
	defer response.Body.Close()
	if response.StatusCode != 202 {
		t.Fatalf("turn %s: %d", key, response.StatusCode)
	}
}

func terminalEvents(history []Event) []string {
	var kinds []string
	for _, event := range history {
		switch event.Type {
		case "turn.completed", "turn.interrupted", "approval.required", "operation.failed":
			kinds = append(kinds, event.Type)
		}
	}
	return kinds
}

// An operation journals one turn.completed, after Jev's follow-up, and the
// next turn is accepted as soon as it can be read. On 25 December 2026 a
// client that chained its turns was refused every second one.
func TestAnOperationEndsOnceAndTheNextTurnIsAcceptedAtOnce(t *testing.T) {
	s, ts, client, _ := testServerWith(t, func(_ Config, deps *Dependencies) {
		deps.Start.Continue.Judge = &application.Judge{Port: doubtingJudge{}, FinalCheck: true}
		deps.Resolve.Continue.Judge = deps.Start.Continue.Judge
	})
	id := newServiceSession(t, ts, client)
	for turn := 1; turn <= 4; turn++ {
		postTurn(t, s, ts, client, id, "chained-turn-key-000"+string(rune('0'+turn)))
		var history []Event
		for {
			read, changed, err := s.events.Read(id, 0)
			if err != nil {
				t.Fatal(err)
			}
			if history = read; len(terminalEvents(history)) >= turn {
				break
			}
			<-changed
		}
		kinds := eventKinds(history)
		if ends := terminalEvents(history); len(ends) != turn || kinds[len(kinds)-1] != "turn.completed" || strings.Count(strings.Join(kinds, " "), "jev.final_check") != turn || strings.Count(strings.Join(kinds, " "), "turn.started") != 2*turn {
			t.Fatalf("turn %d: %v", turn, kinds)
		}
	}
}

// A cancelled turn ends in turn.interrupted alone, not in a failure too.
func TestACancelledTurnIsNotAFailedOperation(t *testing.T) {
	model := untilCancelledModel{asked: make(chan struct{}, 1)}
	s, ts, client, _ := testServerWith(t, func(_ Config, deps *Dependencies) {
		deps.Start.Continue.Models = model
	})
	id := newServiceSession(t, ts, client)
	postTurn(t, s, ts, client, id, "cancelled-turn-key-0001")
	<-model.asked
	session, err := s.sessions.Load(context.Background(), domainID(t, id))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"expected_revision": session.Export().Revision})
	response := apiRequest(t, client, "POST", ts.URL+"/v1/sessions/"+id+"/cancel", string(body), "")
	response.Body.Close()
	if response.StatusCode != 202 {
		t.Fatalf("cancel: %d", response.StatusCode)
	}
	history := waitForTurn(t, s, id)
	if ends := terminalEvents(history); len(ends) != 1 || ends[0] != "turn.interrupted" {
		t.Fatalf("%v", eventKinds(history))
	}
	var payload struct {
		Result struct{ Status string } `json:"result"`
	}
	if err := json.Unmarshal(history[len(history)-1].Payload, &payload); err != nil || payload.Result.Status != "interrupted" {
		t.Fatalf("%s %v", history[len(history)-1].Payload, err)
	}
}

// Whatever the loop said, an operation that ended with its turn finished
// journals its end: a client waits for that event.
func TestAnOperationAlwaysHasAnEnd(t *testing.T) {
	for name, tc := range map[string]struct {
		ended domain.SessionStatus
		err   error
		want  string
	}{
		"said":               {domain.StatusComplete, nil, "turn.completed"},
		"not said":           {"", nil, "turn.completed"},
		"cancelled too late": {"", context.Canceled, "turn.completed"},
		"failed afterwards":  {domain.StatusComplete, errors.New("disk full"), "operation.failed"},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, _, _ := testServer(t)
			session, err := domain.NewSession("0123456789abcdef0123456789abcdef", domain.Workspace(s.Config.Workspace), "test/model")
			if err != nil {
				t.Fatal(err)
			}
			if err := session.BeginTurn("hi", nil); err != nil {
				t.Fatal(err)
			}
			if err := session.CompleteAssistant(root.CompletionResult{Message: root.Message{Role: root.RoleAssistant, Content: "hello"}}); err != nil {
				t.Fatal(err)
			}
			id := string(session.ID())
			s.registerOperation(id, func() {})
			s.endOperation(id, "operation-1", tc.ended, tc.err, &session)
			history, _, err := s.events.Read(id, 0)
			if ends := terminalEvents(history); err != nil || len(ends) != 1 || ends[0] != tc.want || s.cancelOperation(id) {
				t.Fatalf("%v %v", ends, err)
			}
		})
	}
}

// A process that ended between a saved answer and the operation's end leaves
// the turn to be journaled at the next start; one whose journal is gone, or
// already has its end, is left alone.
func TestRecoveryEndsATurnWhoseAnswerWasSaved(t *testing.T) {
	for name, tc := range map[string]struct {
		before []string
		want   int
	}{
		"the end is missing": {[]string{"operation.accepted", "turn.started"}, 1},
		"the end is there":   {[]string{"operation.accepted", "turn.completed", "jev.final_check"}, 1},
		"no journal":         {nil, 0},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, _, _ := testServer(t)
			session, err := domain.NewSession("0123456789abcdef0123456789abcdef", domain.Workspace(s.Config.Workspace), "test/model")
			if err != nil {
				t.Fatal(err)
			}
			if err := session.BeginTurn("hi", nil); err != nil {
				t.Fatal(err)
			}
			if err := session.CompleteAssistant(root.CompletionResult{Message: root.Message{Role: root.RoleAssistant, Content: "hello"}}); err != nil {
				t.Fatal(err)
			}
			session.SetServiceMetadata("alice", 0, "operation-1")
			if err := s.sessions.Save(context.Background(), session); err != nil {
				t.Fatal(err)
			}
			id := string(session.ID())
			for _, kind := range tc.before {
				if _, err := s.events.Append(id, "operation-1", kind, nil); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				if err := recoverSessions(s.sessions, s.events, newUnreadableJournals(func(line string) { t.Error(line) })); err != nil {
					t.Fatal(err)
				}
			}
			history, _, err := s.events.Read(id, 0)
			if err != nil || len(terminalEvents(history)) != tc.want {
				t.Fatalf("%v %v", eventKinds(history), err)
			}
		})
	}
}
