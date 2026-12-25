package ceremonyhost

import (
	"context"
	"strings"
	"testing"

	"github.com/underpass-ai/AXLR/tui/application"
)

// A turn whose files' names make its English summary read as Spanish is
// written with a summary without names; the evidence keeps them. On 25
// December 2026 the entry of such a turn was dropped.
func TestATurnOfFilesNamedInAnotherLanguageIsStillWritten(t *testing.T) {
	leans := map[string]any{"status": "rejected", "error": map[string]any{"code": "invalid_argument", "message": "strict kmp_write_memory refuses summary_en: leans to spanish, not to English; repeats the text word for word, which adds nothing to search. Fix summary_en; never change summary."}}
	var requests []map[string]any
	m := kmpAnswers(t, &requests, leans, map[string]any{"accepted": true, "local_refs": map[string]any{"turn": "ws:abc:entry:turn:1"}})
	entry := application.TurnEntry{About: "ws:abc", Key: "axlr:turn:abc:0", Summary: "Turn 1: 1 file written (con espacios ñ.txt).", Evidence: []string{"local_write con espacios ñ.txt"}}
	ref, err := m.RecordTurn(context.Background(), entry)
	if err != nil || ref != "ws:abc:entry:turn:1" || len(requests) != 2 {
		t.Fatalf("%q %v after %d requests", ref, err, len(requests))
	}
	memory := requests[1]["memories"].([]any)[0].(map[string]any)
	if _, has := memory["summary_en"]; has || memory["summary"] != plainTurnSummary || !strings.Contains(memory["evidence"].(string), "con espacios ñ.txt") || requests[1]["idempotency_key"] != entry.Key {
		t.Fatalf("retry %+v", requests[1])
	}
	// A second refusal is final.
	requests = nil
	m = kmpAnswers(t, &requests, leans, leans)
	if _, err := m.RecordTurn(context.Background(), entry); err == nil || len(requests) != 2 {
		t.Fatalf("%v after %d requests", err, len(requests))
	}
}
