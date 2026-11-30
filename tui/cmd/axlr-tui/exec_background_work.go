package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/underpass-ai/AXLR/tui/application"
)

type backgroundWorkKey struct{}

// unfinishedPlans names the plans the console runs in its background,
// such as application.PlanRunner.
type unfinishedPlans interface{ Unfinished() []string }

// withBackgroundWork lets an execution's result see the plans the
// console started in its background: --exec ends with its process, and
// so does that work.
func withBackgroundWork(ctx context.Context, plans unfinishedPlans) context.Context {
	return context.WithValue(ctx, backgroundWorkKey{}, plans)
}

// backgroundWorkOf says what background work the run leaves undone, "" for
// none. Until 30 November 2026 a plan approved under --exec ended the run
// completed while its tasks never ran (issue #292).
func backgroundWorkOf(ctx context.Context) string {
	plans, _ := ctx.Value(backgroundWorkKey{}).(unfinishedPlans)
	if plans == nil {
		return ""
	}
	ids := plans.Unfinished()
	if len(ids) == 0 {
		return ""
	}
	return fmt.Sprintf("plan %s is approved, but its tasks run in the console's background, which --exec does not keep: none ran; it is left interrupted with its tasks pending, start it from /plan in the console", strings.Join(ids, ", "))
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
