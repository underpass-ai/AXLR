package application

import (
	"context"
	"errors"
	"time"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// routingOf is the routing that chooses the model of the session's next
// request: the execution's, unless a ceremony asks a model of its own,
// such as the planner, which it keeps.
func routingOf(s domain.Session) (domain.ExecutionRouting, bool) {
	routing, has := s.Routing()
	if !has {
		return domain.ExecutionRouting{}, false
	}
	if run, live := s.Ceremony(); live && run.Model != "" {
		return domain.ExecutionRouting{}, false
	}
	return routing, true
}

// ceremonyModelRefusal refuses a request a ceremony sends to a model of
// its own (the planner) when the session's routing keeps every request on
// this host and that model is not on it: routingOf leaves such a request
// to the ceremony, but never off the host (until 30 November 2026 it went
// to the planner wherever it ran, issue #287). A console that knows
// nothing of the model refuses it too.
func (u ContinueTurnUseCase) ceremonyModelRefusal(ctx context.Context, s domain.Session) error {
	routing, routed := s.Routing()
	run, live := s.Ceremony()
	if !routed || routing.AllowsRemote() || !live || run.Model == "" {
		return nil
	}
	if u.Routing != nil && u.Routing.RouteFacts(ctx, root.ModelID(run.Model)).Local {
		return nil
	}
	return &RouteUnavailableError{Summary: "the ceremony's model " + run.Model + " runs off this host, and the execution's routing allows no remote provider"}
}

// rankRoutes ranks the routing's candidates for a request of counted
// tokens: what the console knows of each, the request's size as each is
// estimated to count it, the routing's narrowing of each cap, and each
// model's recent requests. A store that cannot be read ranks on priors.
func (u ContinueTurnUseCase) rankRoutes(ctx context.Context, routing domain.ExecutionRouting, counted int) (domain.RouteRanking, error) {
	if u.Routing == nil {
		return domain.RouteRanking{}, errors.New("this console cannot route an execution's requests: it knows nothing of the candidate models")
	}
	now := time.Now()
	models := routing.Candidates()
	stats := map[root.ModelID]domain.ModelStats{}
	if u.ModelStats != nil {
		if read, err := u.ModelStats.ModelStats(ctx, models, now); err == nil {
			stats = read
		}
	}
	candidates := make([]domain.RouteCandidate, 0, len(models))
	for _, model := range models {
		candidate := u.Routing.RouteFacts(ctx, model)
		candidate.Model = model
		candidate.Cap = routing.Cap(candidate.Cap)
		candidate.Tokens = u.Scale.Estimate(model, counted)
		candidate.Stats = stats[model]
		if catalogPriced(routing, candidate) {
			candidate.PromptRate, candidate.CompletionRate, candidate.RatesKnown = u.Routing.CatalogPrice(ctx, model)
		}
		candidates = append(candidates, candidate)
	}
	return domain.RankRoutes(routing, candidates, now), nil
}

// catalogPriced reports whether a candidate's catalog price is worth
// asking: a remote model the routing may ask, whose cost ranks it or meets
// a ceiling, and whose requests never reported a cost. A routing without
// remote providers never reads the catalog.
func catalogPriced(routing domain.ExecutionRouting, candidate domain.RouteCandidate) bool {
	if candidate.Local || !candidate.Reachable || candidate.RatesKnown || !routing.AllowsRemote() {
		return false
	}
	if routing.Objective() != domain.RoutingCost && routing.MaxRequestUSD() <= 0 {
		return false
	}
	_, observed := candidate.Stats.CostPerToken()
	return !observed
}

// estimatedRequestTokens sizes a request for routing without a token
// counter: its bytes at the default ratio.
func estimatedRequestTokens(guidance root.Message, tools []root.ToolDefinition, messages []root.Message) int {
	bytes := len(guidance.Content)
	for _, tool := range tools {
		bytes += len(tool.Name) + len(tool.Description) + len(tool.Parameters.Bytes())
	}
	for _, message := range messages {
		bytes += len(message.Content) + len(message.Reasoning.Bytes())
		for _, call := range message.ToolCalls {
			bytes += len(call.Name) + len(call.Arguments.Bytes())
		}
	}
	return domain.EstimatedTokens(bytes, 0)
}

// fallsBack reports whether a failed request may be asked again of the
// next candidate: the provider failed it or timed out before showing any
// sign, no text, no reasoning and no call reached the person, and neither
// the caller nor the execution's budget stopped it.
func fallsBack(ctx context.Context, err error, meter *usageMeter, drafted int) bool {
	if err == nil || ctx.Err() != nil || budgetCause(ctx, err) != nil {
		return false
	}
	return drafted == 0 && meter.first.Load() == 0 && meter.streamed() == 0
}

// observeModel adds a request that finished or that the provider failed
// to its model's stats; a request the caller cancelled says nothing of
// the model. A store that cannot be written loses one observation.
func (u ContinueTurnUseCase) observeModel(ctx context.Context, model root.ModelID, sample domain.UsageSample, streamErr error) {
	if u.ModelStats == nil || ctx.Err() != nil {
		return
	}
	_ = u.ModelStats.ObserveModel(context.WithoutCancel(ctx), model, domain.ObservationOf(sample, streamErr != nil, time.Now()))
}
