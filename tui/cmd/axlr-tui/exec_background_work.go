package main

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
)

type backgroundWorkKey struct{}

// backgroundPlans are the plans the console runs in its background, such
// as application.PlanRunner: those still running, those it started, and
// their records.
type backgroundPlans interface {
	Unfinished() []string
	Started() []string
	Records(context.Context) ([]domain.PlanRecord, error)
}

// withBackgroundWork lets an execution's result see the plans the
// console started in its background: --exec ends with its process, and
// so does that work.
func withBackgroundWork(ctx context.Context, plans backgroundPlans) context.Context {
	return context.WithValue(ctx, backgroundWorkKey{}, plans)
}

// backgroundWorkOf says what the plans the run started left undone: the
// status the run ends in instead of completed, and why; "" when every
// plan it started is done, or it started none. A plan still running is
// cut off with the process (interrupted); one that ended partial,
// blocked or interrupted did not do its work (failed). Until 30 November
// 2026 such a run ended completed: first while the plan still ran, then,
// in v0.20.16, when it had already ended partial (issue #292).
func backgroundWorkOf(ctx context.Context) (domain.ExecutionStatus, string) {
	plans, _ := ctx.Value(backgroundWorkKey{}).(backgroundPlans)
	if plans == nil {
		return "", ""
	}
	if ids := plans.Unfinished(); len(ids) > 0 {
		return domain.ExecutionInterrupted, fmt.Sprintf("plan %s is approved, but its tasks run in the console's background, which --exec does not keep: they did not finish; it is left interrupted with its tasks pending, start it from /plan in the console", strings.Join(ids, ", "))
	}
	started := plans.Started()
	if len(started) == 0 {
		return "", ""
	}
	records, err := plans.Records(context.WithoutCancel(ctx))
	if err != nil {
		return domain.ExecutionFailed, "the plans this run started cannot be read: " + err.Error()
	}
	var undone []string
	for _, record := range records {
		if !slices.Contains(started, record.ID) || record.Status == domain.PlanDone {
			continue
		}
		var tasks []string
		for _, task := range record.Tasks {
			if task.Status == domain.TaskDone {
				continue
			}
			line := task.ID + " " + string(task.Status)
			if task.Reason != "" {
				line += " (" + singleLine(task.Reason, 160) + ")"
			}
			tasks = append(tasks, line)
		}
		undone = append(undone, fmt.Sprintf("plan %s ended %s: %s", record.ID, record.Status, strings.Join(tasks, "; ")))
	}
	if len(undone) == 0 {
		return "", ""
	}
	return domain.ExecutionFailed, strings.Join(undone, " · ")
}

// singleLine is text on one line, at most limit runes.
func singleLine(text string, limit int) string {
	text = strings.Join(strings.Fields(text), " ")
	if runes := []rune(text); len(runes) > limit {
		return string(runes[:limit]) + "…"
	}
	return text
}

type judgeKey struct{}

// withJudge lets an execution's result say when Jev was refused.
func withJudge(ctx context.Context, judge *application.Judge) context.Context {
	return context.WithValue(ctx, judgeKey{}, judge)
}

// judgeOf is the console's Jev, nil without one.
func judgeOf(ctx context.Context) *application.Judge {
	judge, _ := ctx.Value(judgeKey{}).(*application.Judge)
	return judge
}
