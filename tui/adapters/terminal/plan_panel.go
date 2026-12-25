package terminal

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// PlanPanelPort is the plan runner as the console shows it.
type PlanPanelPort interface {
	Records(ctx context.Context) ([]domain.PlanRecord, error)
	Start(ctx context.Context, planID string) error
	Events() <-chan application.PlanEvent
}

// planEventMsg carries one plan change into the program.
type planEventMsg application.PlanEvent

// PlanPanel shows the plans: their tasks, waves and syncs. Renders read the
// cache only; it is refreshed on open and on every event.
type PlanPanel struct {
	Records []domain.PlanRecord
}

func readPlanEvent(ch <-chan application.PlanEvent) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		event, ok := <-ch
		if !ok {
			return nil
		}
		return planEventMsg(event)
	}
}

func (m AppModel) subscribePlans() tea.Cmd {
	if m.deps.Plans == nil {
		return nil
	}
	return readPlanEvent(m.deps.Plans.Events())
}

func (m AppModel) loadPlans() AppModel {
	if m.deps.Plans == nil {
		return m
	}
	records, err := m.deps.Plans.Records(m.lifetime.ctx)
	if err != nil {
		m.Status.Error = m.Theme.ErrorText(err)
		return m
	}
	m.PlanPanel.Records = records
	return m
}

// activePlans are the plans that are not over, newest first.
func (m AppModel) activePlans() []domain.PlanRecord {
	var out []domain.PlanRecord
	for _, record := range m.PlanPanel.Records {
		if !record.Status.Terminal() {
			out = append(out, record)
		}
	}
	return out
}

func (m AppModel) openPlanPanel() AppModel {
	m = m.loadPlans()
	m.Info = m.themedTranscript()
	w, h := OverlayBodySize(m.Layout.Width, m.Layout.Height-1)
	m.Info.SetWidth(w)
	m.Info.Viewport.SetHeight(max(1, h-2))
	m.Info.SetContent(planPanelContent(m.PlanPanel.Records, m.Theme, time.Now()))
	m.Info.Viewport.GotoTop()
	m.overlay = "plans"
	m.Status.Error = ""
	return m
}

func (m AppModel) refreshPlanPanel() AppModel {
	if m.overlay != "plans" {
		return m
	}
	m = m.loadPlans()
	offset := m.Info.Viewport.YOffset()
	m.Info.SetContent(planPanelContent(m.PlanPanel.Records, m.Theme, time.Now()))
	m.Info.Viewport.SetYOffset(offset)
	return m
}

// planPanelContent lists the newest plans first: each one's status, tasks
// and syncs, and the files each finished task changed. On 10 October 2026 a
// plan that had run green left no trace once it ended: not its outcome nor
// the files it changed.
func planPanelContent(records []domain.PlanRecord, theme Theme, now time.Time) string {
	if len(records) == 0 {
		return theme.T("plans.nothing")
	}
	records = append([]domain.PlanRecord(nil), records...)
	sort.SliceStable(records, func(i, j int) bool { return records[i].Updated.After(records[j].Updated) })
	var lines []string
	for i, plan := range records {
		if i >= 8 {
			break
		}
		if i > 0 {
			lines = append(lines, "")
		}
		row := theme.Tf("plans.row", plan.ID, theme.T("plans.status."+string(plan.Status)), theme.Tn("count.tasks", len(plan.Tasks), len(plan.Tasks)), theme.Tn("count.waves", plan.Waves, plan.Waves))
		if when := relativeTime(plan.Updated, now, theme); when != "" {
			row += " · " + when
		}
		lines = append(lines, row)
		if brief := singleLine(plan.Brief); brief != "" {
			lines = append(lines, theme.Tf("plans.brief", ansi.Truncate(brief, 100, "…")))
		}
		if plan.Error != "" {
			lines = append(lines, "  "+plan.Error)
		}
		for _, t := range plan.Tasks {
			detail := theme.T("plans.task." + string(t.Status))
			if t.Status == domain.TaskRunning && t.Step != "" {
				detail += " · " + t.Step
			}
			if t.Reason != "" {
				detail += " · " + t.Reason
			}
			if t.Session != "" {
				// troubleshooting.md tells the person to find a task's
				// session here; the short form matches the picker's.
				detail += theme.Tf("plans.taskSession", shortSessionID(t.Session))
			}
			lines = append(lines, theme.Tf("plans.taskRow", t.Wave, t.ID, detail))
			if t.Handback != nil {
				for _, note := range t.Handback.Notes {
					lines = append(lines, theme.Tf("plans.note", note.From, note.To, note.Text))
				}
				for _, q := range t.Handback.Questions {
					lines = append(lines, theme.Tf("plans.question", q))
				}
				if len(t.Handback.Changed) > 0 {
					lines = append(lines, theme.Tf("plans.changed", strings.Join(t.Handback.Changed, ", ")))
				}
			}
		}
		for _, s := range plan.Syncs {
			row := theme.Tf("plans.syncRow", s.Wave, syncVerdict(theme, s.Verdict))
			if s.Rounds > 0 {
				// "0 rounds" said nothing on 12 October 2026.
				row += theme.Tn("plans.syncRounds", s.Rounds, s.Rounds)
			}
			lines = append(lines, row)
		}
	}
	return strings.Join(lines, "\n")
}

// planKey handles the panel's keys: r runs again an interrupted plan, n
// starts a new one. Another letter with nothing to scroll starts the message
// the person is writing: the panel closes and it goes to the composer. Plan
// mode stays as it was, for only n turns a prompt into a brief. On 25
// December 2026 a message typed over the panel lost its letters.
func (m AppModel) planKey(k tea.KeyPressMsg) (AppModel, tea.Cmd) {
	switch k.String() {
	case "r":
		for _, record := range m.PlanPanel.Records {
			if record.Status == domain.PlanInterrupted {
				if err := m.deps.Plans.Start(m.lifetime.ctx, record.ID); err != nil {
					m.Status.Error = m.Theme.ErrorText(err)
					return m, nil
				}
				m.Status.Error = ""
				return m.refreshPlanPanel(), nil
			}
		}
		// Nothing to resume: r is said to do nothing and is a letter too.
		m.Status.Error = m.Theme.T("plans.nothingInterrupted")
	case "n":
		m.overlay = ""
		return m.armPlanMode()
	}
	if writes(k) && m.Info.Viewport.AtTop() && m.Info.Viewport.AtBottom() {
		notice := m.Status.Error
		m.overlay = ""
		next, cmd := m.typeIntoComposer(k)
		if k.String() == "r" {
			next.Status.Error = notice
		}
		return next, cmd
	}
	m.Info.Viewport, _ = m.Info.Viewport.Update(k)
	return m, nil
}

// writes says whether k types a character.
func writes(k tea.KeyPressMsg) bool { return k.Text != "" && k.Mod&^tea.ModShift == 0 }

// typeIntoComposer hands k to the composer, once what took the keys before
// it has let go.
func (m AppModel) typeIntoComposer(k tea.KeyPressMsg) (AppModel, tea.Cmd) {
	next, cmd := m.Update(k)
	if model, ok := next.(AppModel); ok {
		return model, cmd
	}
	return m, cmd
}

// armPlanMode sets plan mode for the next prompt and says so: the next
// prompt becomes a plan's brief, whatever it asks.
func (m AppModel) armPlanMode() (AppModel, tea.Cmd) {
	m, cmd := m.switchMode(domain.ModePlan)
	if m.Status.Error == "" {
		m.Status.Notice = m.Theme.T("notice.planArmed")
	}
	return m, cmd
}

// planWithGoal is /plan with the goal after it: plan mode, then the goal
// sent as its brief, in one step. On 14 October 2026 "/plan Añade Min…"
// was refused with "usage: /plan", and the goal had to go in a second
// message after n in the plans panel. A ceremony waiting for the person
// shows its card first, as bare /plan does; the draft stays.
func (m AppModel) planWithGoal(goal string) (tea.Model, tea.Cmd) {
	if _, awaiting := m.incidentRun(); awaiting {
		return m.openIncidentCard(), nil
	}
	changed, cmd := m.armPlanMode()
	if changed.Status.Error != "" {
		// Refused (busy, a call pending): the draft stays as typed.
		return changed, cmd
	}
	changed.Status.Notice = ""
	changed.Composer.Input.SetValue(goal)
	return changed.submitDraft()
}

// planBadge is the footer's word about a running plan:
// plan <slug> · wave 2/3 · t4 green 2/3.
func (m AppModel) planBadge() string {
	for _, plan := range m.activePlans() {
		if plan.Status != domain.PlanRunning {
			continue
		}
		wave, current := 0, ""
		for _, t := range plan.Tasks {
			if t.Status == domain.TaskRunning {
				wave, current = t.Wave, fmt.Sprintf("%s %s", t.ID, t.Step)
			}
		}
		if current == "" {
			return m.Theme.Tf("plans.badgeSync", plan.ID)
		}
		return m.Theme.Tf("plans.badge", plan.ID, wave, plan.Waves, current)
	}
	return ""
}

// shortSessionID is the first eight hex digits of a session id, enough to
// tell sessions apart in a list and to find them in Ctrl+O.
func shortSessionID(id domain.SessionID) string {
	return string(id[:min(len(id), 8)])
}
