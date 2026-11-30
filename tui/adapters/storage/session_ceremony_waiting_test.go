package storage

import (
	"testing"

	"github.com/underpass-ai/AXLR/tui/domain"
)

// A /ceremony run that waits outside the console stays waiting across a
// restart (issue #276).
func TestCeremonySidecarKeepsTheWaitingState(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	run := domain.CeremonyRun{Definition: "qa_gate2", Version: "1.0", Instance: "axlr-x-1", Step: "work", Iteration: 1, Generic: &domain.GenericRun{Prompts: map[string]string{"work": "Write the note."}, Terminal: []string{"COMPLETED"}, Waiting: "GATE"}}
	id := domain.SessionID("0123456789abcdef0123456789abcdef")
	if err := store.writeCeremony(id, &run); err != nil {
		t.Fatal(err)
	}
	read := store.readCeremony(id)
	if read == nil || !read.WaitsOutside() || read.Generic.Waiting != "GATE" {
		t.Fatalf("read %+v", read)
	}
}
