package service

import (
	"testing"

	"github.com/underpass-ai/AXLR/tui/application"
)

// Issue #315: the service journals how Jev's final check ended, a skip
// with its reason, as `axlr-tui --exec --json` writes it.
func TestTheServiceJournalsHowTheFinalCheckEnded(t *testing.T) {
	s, _, _, _ := testServerWith(t, nil)
	const id = "0123456789abcdef0123456789abcdef"
	for _, outcome := range []application.FinalCheckOutcome{
		{Status: application.FinalCheckSkipped, Reason: application.FinalCheckToolCallsSpent},
		{Status: application.FinalCheckFailed, Error: "OpenRouter HTTP 503"},
	} {
		if err := s.recordApplicationEvent(id, "op", "actor", "request", application.Event{Kind: application.EventFinalCheck, FinalCheck: &outcome}, nil); err != nil {
			t.Fatal(err)
		}
	}
	history, _, err := s.events.Read(id, 0)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, event := range history {
		if event.Type == "jev.final_check" {
			got = append(got, string(event.Payload))
		}
	}
	want := []string{`{"reason":"tool_calls_spent","status":"skipped"}`, `{"error":"OpenRouter HTTP 503","status":"failed"}`}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("jev.final_check events %q, want %q", got, want)
	}
}
