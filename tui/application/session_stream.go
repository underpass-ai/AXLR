package application

import (
	"context"
	"errors"
	"time"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// sessionStream is the session's request path for a model request the
// console makes on the session's behalf outside its turn's own requests:
// the incident ceremony's fresh-context reviewer. Each request is refused
// past the execution's budget, goes to the model the routing ranks first
// when the session has one, and is itemized in the ledger, the receipt
// and the model's stats like any other. Until 30 November 2026 the
// reviewer streamed on its own, outside all four (issue #291).
type sessionStream struct {
	u       ContinueTurnUseCase
	session domain.Session
	emit    func(Event) error
}

var _ ModelStreamPort = sessionStream{}

func (g sessionStream) Stream(ctx context.Context, req root.CompletionRequest, onText func(root.Text) error) (root.CompletionResult, error) {
	if g.u.Models == nil {
		return root.CompletionResult{}, errors.New("no model is connected")
	}
	if err := g.u.requestRefusal(ctx, g.session); err != nil {
		return root.CompletionResult{}, err
	}
	route := domain.RouteReason("")
	if routing, routed := routingOf(g.session); routed {
		size := 0
		if len(req.Messages) > 0 {
			size = estimatedRequestTokens(req.Messages[0], req.Tools, req.Messages[1:])
		}
		ranking, err := g.u.rankRoutes(ctx, routing, size)
		if err != nil {
			return root.CompletionResult{}, err
		}
		if len(ranking.Ranked) == 0 {
			return root.CompletionResult{}, &RouteUnavailableError{Summary: ranking.Summary()}
		}
		req.Model, route = ranking.Ranked[0].Model, domain.RouteRanked
	}
	started := time.Now()
	meter := &usageMeter{started: started}
	g.u.recordReceipt(ctx, g.session, domain.ReceiptEntry{Kind: domain.ReceiptRequestStarted, At: started, Model: req.Model, Route: route})
	result, err := g.u.Models.Stream(meter.watch(ctx), req, func(delta root.Text) error {
		meter.mark()
		meter.addText(len(delta))
		return onText(delta)
	})
	streamErr := errors.Join(err, ctx.Err())
	sample := g.u.usageSample(req.Model, result, streamErr, meter)
	emit := g.emit
	if emit == nil {
		emit = func(Event) error { return nil }
	}
	g.u.recordUsage(ctx, g.session, sample, emit)
	g.u.recordReceipt(ctx, g.session, domain.ReceiptEntry{Kind: domain.ReceiptRequestEnded, At: time.Now(), Usage: sample, Status: requestStatus(streamErr)})
	g.u.observeModel(ctx, req.Model, sample, streamErr)
	return result, err
}

type sessionStreamKey struct{}

// withSessionStream hands a step's handling the session's request path.
func withSessionStream(ctx context.Context, stream ModelStreamPort) context.Context {
	return context.WithValue(ctx, sessionStreamKey{}, stream)
}

// sessionStreamOf is the request path withSessionStream handed, nil when
// none was.
func sessionStreamOf(ctx context.Context) ModelStreamPort {
	stream, _ := ctx.Value(sessionStreamKey{}).(ModelStreamPort)
	return stream
}
