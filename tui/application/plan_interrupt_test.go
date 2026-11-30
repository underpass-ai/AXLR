package application

import (
	"testing"

	"github.com/underpass-ai/AXLR/tui/domain"
)

// Issue #292: a plan stopped before its end leaves no task "running": the
// task it was on is pending again, so a later start runs it.
func TestAnInterruptedPlanPutsItsRunningTaskBackToPending(t *testing.T) {
	record := domain.PlanRecord{Status: domain.PlanRunning, Tasks: []domain.PlanTask{{ID: "add-sub", Status: domain.TaskRunning}, {ID: "add-mul", Status: domain.TaskPending}, {ID: "done", Status: domain.TaskDone}}}
	interruptPlan(&record)
	if record.Status != domain.PlanInterrupted || record.Tasks[0].Status != domain.TaskPending || record.Tasks[1].Status != domain.TaskPending || record.Tasks[2].Status != domain.TaskDone {
		t.Fatalf("%+v", record)
	}
	if got := (&PlanRunner{}).Unfinished(); len(got) != 0 {
		t.Fatalf("unfinished %v", got)
	}
}
