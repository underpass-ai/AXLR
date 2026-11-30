package application

import (
	"context"
	"testing"

	"github.com/underpass-ai/AXLR/tui/domain"
)

// Issue #268: a memory the execution writes with axlr_remember carries the
// execution's correlation ids as labels, as its turn entries do.
func TestRememberedMemoryCarriesTheCorrelation(t *testing.T) {
	s := rememberSession(t, domain.ModeNormal)
	if err := s.SetCorrelation(domain.ExecutionCorrelation{BotID: "qa-bot2", TaskID: "task-2", ExecutionID: "exec-2", TraceID: "trace-2"}); err != nil {
		t.Fatal(err)
	}
	labels := &contextLabels{labels: map[domain.SessionID]domain.SessionLabel{s.Export().ID: {About: "project:AXLR"}}}
	recorder := &rememberRecorder{answer: map[string]any{"accepted": true}}
	u := HostToolUseCase{Memory: recorder, Labels: labels}
	if outcome, err := u.Execute(context.Background(), s, rememberIdentity(t), mustObject(t, `{"kind":"observation","text":"Faro's calc module has one function, add.","evidence":["calc/calc.go:1 func add"]}`)); err != nil || outcome.IsError {
		t.Fatalf("%+v %v", outcome, err)
	}
	got := recorder.requests[0].Labels
	for label, want := range map[string]string{"bot_id": "qa-bot2", "task_id": "task-2", "execution_id": "exec-2", "trace_id": "trace-2", "session": string(s.ID())} {
		if len(got[label]) != 1 || got[label][0] != want {
			t.Fatalf("labels %v", got)
		}
	}
}

// The memory Jev settles for a turn carries them too.
func TestSettledMemoryCarriesTheCorrelation(t *testing.T) {
	c, _, _, _ := sessionCeremonyFor(t, &fakeEngine{})
	c.Judge = &scriptedJudge{gate: 0.8, sentence: "Las fechas del parser se guardan en UTC, como pide la RFC 3339", sentenceP: 0.7, kind: "decision"}
	s := turnSession(t)
	if err := s.SetCorrelation(domain.ExecutionCorrelation{BotID: "qa-bot2", TaskID: "task-2"}); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginTurn("añade hola.txt y comprueba", turnTools()); err != nil {
		t.Fatal(err)
	}
	c.BeginTurn(context.Background(), &s)
	settleTurnOn(t, &s, settleAnswer)
	if err := c.EndTurn(context.Background(), &s); err != nil {
		t.Fatal(err)
	}
	journal := c.Journal.(*journalStub)
	if len(journal.settled) != 1 || journal.settled[0].Labels["bot_id"][0] != "qa-bot2" || journal.settled[0].Labels["task_id"][0] != "task-2" {
		t.Fatalf("settled %+v", journal.settled)
	}
}
