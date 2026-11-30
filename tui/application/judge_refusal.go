package application

import (
	"context"
	"errors"
	"sync"

	"github.com/underpass-ai/AXLR/tui/domain"
)

// JudgeRefusal is Jev's provider refusing its requests in a way asking
// again will not fix: the key (401, 403), the organization's credits (402),
// or, through OpenRouter, a model it does not serve.
type JudgeRefusal struct {
	Status  int
	Message string
}

func (e *JudgeRefusal) Error() string { return e.Message }

// Lasting is true: a refusal of the key or the credits holds for the
// session.
func (e *JudgeRefusal) Lasting() bool { return true }

// GuardedJudgement is a JudgementPort that stops asking once TypeSafe
// refused for good: every later question gets the same refusal without a
// request, so the final check, axlr_judge and the settlement all stop.
// Until 30 November 2026 the console asked on every turn and said nothing
// (issue #298).
type GuardedJudgement struct {
	Port JudgementPort

	mu      sync.Mutex
	refusal *JudgeRefusal
	told    bool
}

var _ JudgementPort = (*GuardedJudgement)(nil)

func (g *GuardedJudgement) Judge(ctx context.Context, question JudgementQuestion) (JudgementVerdict, error) {
	g.mu.Lock()
	refused := g.refusal
	g.mu.Unlock()
	if refused != nil {
		return JudgementVerdict{}, refused
	}
	verdict, err := g.Port.Judge(ctx, question)
	var refusal *JudgeRefusal
	if errors.As(err, &refusal) {
		g.mu.Lock()
		if g.refusal == nil {
			g.refusal = refusal
		}
		g.mu.Unlock()
	}
	return verdict, err
}

// Refused is the refusal that stopped Jev, nil while it answers.
func (g *GuardedJudgement) Refused() *JudgeRefusal {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.refusal
}

// tell reports the refusal once: true the first time it is asked after
// Jev was refused.
func (g *GuardedJudgement) tell() (*JudgeRefusal, bool) {
	if g == nil {
		return nil, false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.refusal == nil || g.told {
		return g.refusal, false
	}
	g.told = true
	return g.refusal, true
}

// JudgeUnavailableNotice is the line the person and the execution's
// result read once Jev is refused.
func JudgeUnavailableNotice(refusal *JudgeRefusal) string {
	return "Jev is unavailable for the rest of this console: " + refusal.Message + "; answers are not checked and turns are not settled by Jev"
}

// tellJudgeRefusal tells the person, once per console, that Jev was
// refused and stopped: a line after the turn, kept with the session, so
// a check that no longer runs is never taken for one that passed.
func tellJudgeRefusal(ctx context.Context, s *domain.Session, u ContinueTurnUseCase, emit func(Event) error) error {
	guard, ok := u.judgePort().(*GuardedJudgement)
	if !ok || s.Status() != domain.StatusComplete {
		return nil
	}
	refusal, first := guard.tell()
	if !first {
		return nil
	}
	next := *s
	if err := next.AddTurnFailure(domain.TurnFailure{Message: bounded(JudgeUnavailableNotice(refusal), domain.MaxTurnFailureRunes)}); err != nil {
		return nil // a line that cannot be added does not fail the turn
	}
	if err := u.Store.Save(context.WithoutCancel(ctx), next); err != nil {
		return err
	}
	*s = next
	return emitSession(s, emit)
}

// judgePort is the console's Jev port: the final check's, or the
// settlement's when only it asks Jev.
func (u ContinueTurnUseCase) judgePort() JudgementPort {
	if u.Judge != nil && u.Judge.Port != nil {
		return u.Judge.Port
	}
	if u.Session != nil {
		return u.Session.Judge
	}
	return nil
}
