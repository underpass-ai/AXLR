package application

import (
	"context"
	"errors"
	"strings"
	"time"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

type ContinueTurnUseCase struct {
	// Context projects the transcript; nil derives the budget from Windows.
	Context ModelContextPort
	// Windows sizes the default projection to the session model: its window
	// when known, the prompt budget otherwise; nil uses the default prompt
	// budget.
	Windows    ModelContextWindowPort
	Validation ToolArgumentValidationPort
	// Approval is the policy of the use case driving this turn, set by
	// StartTurnUseCase, ResolveToolUseCase and AgentTurnUseCase from their
	// own: the head's admission lets a call it approves without a card run
	// without a why. nil refuses every side effect without one.
	Approval       ToolApprovalPolicyPort
	Models         ModelStreamPort
	Store          SessionStorePort
	Diagnostics    DiagnosticPort
	PluginGuidance func(context.Context) (string, error)
	// Engines words the paragraph of each engine the session has (what
	// the console does with it and what the model never does); nil
	// writes none.
	Engines       EngineGuidancePort
	PluginSkills  PluginSkillPort
	SessionLabels SessionLabelsPort
	// Ceremonies drives MADE for the debug and delivery modes; nil without MADE.
	Ceremonies *CeremonyDriver
	// Session runs the session's own MADE instance and journal; nil
	// without MADE.
	Session *SessionCeremony
	// SelfRepair serves the model's repair requests; nil hides nothing but
	// refuses the request with the reason.
	SelfRepair RepairRequestPort
	// Judge enables TypeSafe Jev; nil, the default, offers no axlr_judge and
	// runs no final check.
	Judge *Judge
	// Calibration learns each model's bytes per prompt token from the
	// requests it serves; nil measures nothing.
	Calibration TokenCalibrationPort
	// Remember writes axlr_remember's memories in KMP; nil, without KMP,
	// offers no axlr_remember.
	Remember RememberPort
	// Recall reads KMP for axlr_recall; nil, without KMP, offers none.
	Recall RecallPort
	// ExecGuidance says what a local command can do under the console's exec
	// sandbox (compose.SandboxGuidance); empty without one.
	ExecGuidance string
	// Tokens counts a request's tokens and ContextCap gives the cap for a
	// model (decision D10); nil keeps the byte budgets' cuts. Successor
	// opens the session a capped prompt continues in.
	Tokens     TokenCounterPort
	ContextCap func(root.ModelID) int
	// LocalModel identifies configured local endpoints that compact in place.
	LocalModel func(root.ModelID) bool
	Successor  SuccessorPort
	// Scale learns each model's provider count per counted token; nil
	// takes the count as it is.
	Scale *TokenScale
	// Cuts remembers where each session's last cut of a local model's
	// request stopped, so the next requests send it unchanged
	// (local_context_cuts.go); nil cuts every request afresh.
	Cuts *LocalContextCuts
	// Forge keeps the workspace's forged tools (forged_tools.go); nil, when
	// settings turn them off, offers neither axlr_forge_tool nor
	// axlr_run_tool.
	Forge ForgedToolsPort
	// Catalog reads the catalogs of pre-forged tools (catalog.go); with
	// Forge it offers axlr_catalog and axlr_install_tool, nil offers
	// neither.
	Catalog CatalogPort
	// Publisher uploads forged tools to a catalog's registry
	// (axlr_publish_tool); nil offers it not.
	Publisher ToolPublisherPort
	// Logs reads the console's app log for axlr_logs; nil offers no
	// axlr_logs.
	Logs AppLogPort
	// ToolCalls hears of every finished tool call, for the app log; nil
	// records none.
	ToolCalls ToolCallLogPort
	// Deliverables reads and writes the workspace's deliverables for
	// axlr_deliver; nil offers no axlr_deliver.
	Deliverables DeliverablesPort
	// TurnToolCalls is the turn's tool-call budget (settings'
	// turn_tool_calls); zero means domain.MaxTurnToolCalls.
	TurnToolCalls int
	// ToolFailureStreak ends the turn, and the execution failed, once the
	// model's last answers, that many in a row, each failed alike (stopFailureStreak, in the agent's loop); zero never stops. A
	// run without a person sets it, the console leaves it zero.
	ToolFailureStreak int
	// ModelRetryWaits are the waits before each new attempt at a request
	// the provider failed with an error that may pass (model_retry.go);
	// nil waits defaultModelRetryWaits, an empty slice never retries.
	ModelRetryWaits []time.Duration
	// Usage keeps each session's ledger of tokens, cost and latency, and
	// MaxSessionUSD refuses a session's requests once its known cost
	// reaches it (zero, no limit); nil keeps no ledger (session_usage.go).
	Usage         SessionUsagePort
	MaxSessionUSD float64
	// Receipts journals each request and call as it starts and ends for
	// the execution's receipt; nil keeps no receipt (session_receipt_port.go).
	Receipts SessionReceiptPort
	// Routing tells the router what the console knows of each candidate
	// of a session's routing; a session with a routing and nil Routing
	// has its requests refused. ModelStats keeps what each model's
	// requests said, across sessions, and feeds the ranking; nil observes
	// nothing and ranks on priors (model_routing.go).
	Routing    ModelRoutingPort
	ModelStats ModelStatsPort
	// Language is the console's language code (en, es): the model writes
	// what the console shows of its calls, the why, in it. Empty says
	// nothing.
	Language string
	// Log writes a line to the app log: how each Jev final check ended,
	// skipped included (reportFinalCheck); nil says nothing.
	Log func(string)
}

func (u ContinueTurnUseCase) Execute(ctx context.Context, session *domain.Session, emit func(Event) error) error {
	if session == nil || u.Models == nil || u.Store == nil {
		return errors.New("continue turn requires session, model and store")
	}
	if session.Status() != domain.StatusStreaming || len(session.Pending()) != 0 {
		return errors.New("continue turn requires streaming state without pending calls")
	}
	if emit == nil {
		emit = func(Event) error { return nil }
	}
	var draft strings.Builder
	interrupt := func(cause error) error {
		next := *session
		if stop := budgetCause(ctx, cause); stop != nil {
			// The budget's deadline ended the request: the session says so,
			// and the result reads budget_exceeded from it.
			_ = next.StopAtBudget(stop.Limit)
		}
		if next.Status() == domain.StatusStreaming {
			if err := next.InterruptDraft(root.Text(draft.String())); err != nil {
				return joinCause(cause, err)
			}
		}
		if domain.LastingFailure(cause) && !errors.Is(cause, context.Canceled) {
			// The session says failed to every reader, the service's
			// GetSession too (issue #288).
			next.FailLasting(bounded(cause.Error(), 1000))
		}
		// The caller's cancelled stream must not cancel saving its interrupted draft.
		if err := u.Store.Save(context.WithoutCancel(ctx), next); err != nil {
			return joinCause(cause, err)
		}
		*session = next
		return joinCause(cause, emit(Event{Kind: EventState, State: next.Status()}))
	}
	if err := ctx.Err(); err != nil {
		return interrupt(err)
	}
	// Files the person restored while the turn was interrupted are told
	// before the resumed turn's next request.
	if delivered, err := deliverRestoreNote(ctx, session, u.Store); err != nil {
		return interrupt(err)
	} else if delivered {
		if err := emitSession(session, emit); err != nil {
			return interrupt(err)
		}
	}
	// What the person wrote during the last tool step joins this turn here,
	// before the next request is built, rather than cancelling it.
	if steered, err := applySteer(ctx, session, u.Store, u.Diagnostics); err != nil {
		return interrupt(err)
	} else if steered {
		if err := emitSession(session, emit); err != nil {
			return interrupt(err)
		}
	}
	if pausesOverBudget(*session, u.turnLimit()) {
		// An answer ran the calls that fit and the rest were refused: the
		// turn pauses at the limit, as one refused whole does, rather than
		// asking the model again with no call left.
		next := *session
		if err := next.PauseTurn(); err != nil {
			return err
		}
		if err := u.Store.Save(context.WithoutCancel(ctx), next); err != nil {
			return errors.Join(domain.ErrToolCallLimit, err)
		}
		*session = next
		return errors.Join(domain.ErrToolCallLimit, emitSession(session, emit), emit(Event{Kind: EventState, State: next.Status()}))
	}
	if err := warnCallBudget(ctx, session, u, emit); err != nil {
		return interrupt(err)
	}
	contextCtx, contextSpan := StartDiagnosticSpan(ctx, u.Diagnostics, DiagnosticActionContext, DiagnosticEvent{Messages: len(session.Messages()), Tools: len(session.ToolSnapshot())})
	hostTools := HostTools()
	if u.Judge.offersTool(*session) {
		hostTools = append(hostTools, JudgeTool())
	}
	if u.offersRemember(*session) {
		hostTools = append(hostTools, RememberTool())
	}
	if u.Recall != nil {
		hostTools = append(hostTools, RecallTool())
	}
	if u.offersForge(*session) {
		hostTools = append(hostTools, ForgeTool(), RunTool(), RemoveTool())
		if u.Catalog != nil {
			hostTools = append(hostTools, CatalogTool(), InstallTool())
		}
		if u.Publisher != nil {
			hostTools = append(hostTools, PublishTool())
		}
	}
	if u.Logs != nil {
		hostTools = append(hostTools, LogsTool())
	}
	if u.Deliverables != nil {
		hostTools = append(hostTools, DeliverTool())
	}
	if err := session.EnsureHostTools(hostTools); err != nil {
		contextSpan.End(DiagnosticErrorInvalidState)
		return interrupt(err)
	}
	model := sessionModel(*session)
	messages := markInterrupted(session.Messages(), session.Export().ArchivedDrafts)
	if _, live := session.Ceremony(); !live {
		messages = markSteered(messages)
	}
	if err := u.keepLocal(session, model); err != nil {
		contextSpan.End(DiagnosticErrorInvalidState)
		return interrupt(err)
	}
	projector := u.Context
	if projector == nil {
		budget := projectionBudget(u.Windows, *session)
		if cap, capped := u.capsContext(*session); capped {
			if u.LocalModel == nil || !u.LocalModel(model) {
				cap = 0
			}
			budget = cappedBudget(budget, cap)
		}
		sized, err := NewModelContextProjector(budget)
		if err != nil {
			sized, _ = NewModelContextProjector(domain.ContextBudgetForWindow(0))
		}
		// A compact step starts from the ledger; references to the
		// transcript stay absolute through the origin table.
		if ledgered, origin := ledgerProjection(*session, messages); origin != nil {
			messages, sized = ledgered, sized.WithOrigin(origin)
		}
		projector = sized
	}
	projection, err := projector.Project(messages)
	if replaced := len(session.Messages()) - len(messages) + 1; len(messages) != len(session.Messages()) && err == nil {
		projection.OriginalMessages = len(session.Messages())
		projection.DroppedMessages += replaced
	}
	if err != nil {
		contextSpan.End(DiagnosticErrorInvalidState)
		return interrupt(err)
	}
	snapshot := session.ToolSnapshot()
	guidance := modelHostGuidance(session, u.Engines)
	guidance.Content += root.Text(callBudgetGuidance(u.turnLimit()))
	guidance.Content += root.Text(languageGuidance(u.Language))
	guidance.Content += root.Text(u.ExecGuidance)
	_, _, focused := focusedRun(*session)
	if u.SessionLabels != nil && !focused {
		text, err := sessionContextGuidance(ctx, *session, u.SessionLabels)
		if err != nil {
			contextSpan.End(DiagnosticErrorInvalidState)
			return interrupt(err)
		}
		guidance.Content += root.Text(text)
	}
	tools := SessionTools(*session, snapshot)
	if u.PluginGuidance != nil && !focused && hasTool(tools, HostSkillName) {
		// The skill index lists the session's pinned catalog skills, or
		// the newest installed, and tells the model to open them with
		// axlr_skill: a session not offered that tool does not get it.
		pluginText, err := u.PluginGuidance(WithSessionSkills(ctx, *session))
		if err != nil {
			contextSpan.End(DiagnosticErrorInvalidState)
			return interrupt(err)
		}
		guidance.Content = root.Text(string(guidance.Content) + pluginText)
	}
	if !u.Judge.offersTool(*session) {
		// A session that once had Jev keeps axlr_judge in its snapshot; it is
		// absent from the request while Jev is off.
		tools = withoutTool(tools, HostJudgeName)
	}
	if !u.offersRemember(*session) {
		tools = withoutTool(tools, HostRememberName)
	}
	tools = withRememberAbouts(tools, *session)
	if u.Recall == nil {
		tools = withoutTool(tools, HostRecallName)
	}
	if u.Logs == nil {
		tools = withoutTool(tools, HostLogsName)
	}
	if u.Deliverables == nil {
		tools = withoutTool(tools, HostDeliverName)
	}
	if !u.offersForge(*session) {
		tools = withoutTool(withoutTool(withoutTool(tools, HostForgeToolName), HostRunToolName), HostRemoveToolName)
		tools = withoutTool(withoutTool(withoutTool(tools, HostCatalogName), HostInstallToolName), HostPublishToolName)
	} else {
		if forgingOff(u.Forge) {
			tools = withoutTool(tools, HostForgeToolName)
		}
		if u.Publisher == nil {
			tools = withoutTool(tools, HostPublishToolName)
		}
		if u.Catalog == nil {
			tools = withoutTool(withoutTool(tools, HostCatalogName), HostInstallToolName)
		}
		if session.Mode().HidesWriteTools() {
			// Review mode runs forged tools and reads the catalogs but
			// writes, installs or removes none.
			tools = withoutTool(withoutTool(withoutTool(withoutTool(tools, HostForgeToolName), HostRemoveToolName), HostInstallToolName), HostPublishToolName)
		}
	}
	req := root.CompletionRequest{Model: model, Messages: append([]root.Message{guidance}, asSent(currentTurnReasoning(projection.Messages), session.Corrections(), projection.TurnCompacted)...), Tools: tools}
	// A retry after the server refused a compacted request compacts again
	// from the request as projected, not from the compacted one: a folded
	// request is no transcript suffix, and until 20 November 2026 its retry
	// failed the turn with "cannot compact a context projection".
	retryReq, retryProjection := req, projection
	counted := 0
	localCap := 0
	// localCut is where the cut of a compacted local request stopped,
	// remembered once the request is sent, and compaction what a new cut
	// did, reported then.
	var localCut localFit
	var compaction *domain.ContextCompaction
	// An execution's routing chooses the model of each request among its
	// candidates; past every candidate's cap the turn continues in a
	// successor, as past the session model's (model_routing.go).
	var ranked []domain.RouteCandidate
	if refusal := u.ceremonyModelRefusal(ctx, *session); refusal != nil {
		contextSpan.End(DiagnosticErrorInvalidState)
		return interrupt(refusal)
	}
	if routing, routed := routingOf(*session); routed {
		counted = RequestTokens(u.Tokens, guidance, tools, req.Messages[1:])
		size := counted
		if u.Tokens == nil {
			size = estimatedRequestTokens(guidance, tools, req.Messages[1:])
		}
		ranking, err := u.rankRoutes(ctx, routing, size)
		if err != nil {
			contextSpan.End(DiagnosticErrorInvalidState)
			return interrupt(err)
		}
		if len(ranking.Ranked) == 0 {
			contextSpan.End(DiagnosticErrorInvalidState)
			_, _, compact := compactRun(*session)
			if tokens, cap, successor := ranking.SuccessorCap(); successor && u.Tokens != nil && !compact {
				return interrupt(u.continueInSuccessor(ctx, session, tokens, cap))
			}
			return interrupt(&RouteUnavailableError{Summary: ranking.Summary()})
		}
		ranked, req.Model = ranking.Ranked, ranking.Ranked[0].Model
	} else if cap, capped := u.capsContext(*session); capped {
		counted = RequestTokens(u.Tokens, guidance, tools, req.Messages[1:])
		if u.LocalModel != nil && u.LocalModel(model) {
			localCap = cap
		}
		// A local session's last cut is sent again even when the request
		// would fit whole (local_context_cuts.go).
		if estimated := u.Scale.Estimate(model, counted); estimated > cap || localCap > 0 && u.Cuts.at(session.ID()) > 0 {
			if localCap == 0 {
				contextSpan.End(DiagnosticErrorInvalidState)
				return interrupt(u.continueInSuccessor(ctx, session, estimated, cap))
			}
			var fitErr error
			before := projection
			fitted, fittedCount, fit, fitErr := u.compactLocalRequest(req, messages, &projection, projectionBudget(u.Windows, *session), cap, u.Cuts.at(session.ID()))
			var full *LocalContextLimitError
			if errors.As(fitErr, &full) && u.Scale.Factor(model) > 1 {
				// A learned factor that leaves no room for the request at
				// all is not trusted: the request is fitted as counted and
				// the provider's report corrects the factor. Saved across
				// launches, one odd high ratio otherwise refused every
				// request of a local model before any was sent, and nothing
				// could lower it (21 November 2026). A server that still
				// refuses it is retried below with its own count.
				projection = before
				if counted <= cap {
					fitted, fittedCount, fit, fitErr = req, counted, localFit{}, nil
				} else {
					asCounted := u
					asCounted.Scale = nil
					fitted, fittedCount, fit, fitErr = asCounted.compactLocalRequest(req, messages, &projection, projectionBudget(u.Windows, *session), cap, u.Cuts.at(session.ID()))
				}
			}
			uncutCount := counted
			req, counted, localCut = fitted, fittedCount, fit
			if fitErr != nil {
				contextSpan.End(DiagnosticErrorInvalidState)
				return interrupt(fitErr)
			}
			if localCut.Cut {
				req, counted, compaction = u.reportLocalCut(ctx, *session, retryReq, req, uncutCount, counted, cap, before, projection, localCut)
			}
		}
	}
	if u.Diagnostics != nil {
		promptBudget, _ := u.capsContext(*session)
		_ = u.Diagnostics.Record(DiagnosticEvent{Stage: DiagnosticContextProjected, SpanID: CurrentDiagnosticSpan(contextCtx), Messages: len(req.Messages), Tools: len(req.Tools), OriginalMessages: projection.OriginalMessages, DroppedMessages: projection.DroppedMessages, OriginalBytes: projection.OriginalBytes, ProjectedBytes: projection.ProjectedBytes, ContextCutIndex: projection.CutIndex, PromptBudgetTokens: promptBudget, ReservedTokens: u.reservedTokens(model, localCap)})
	}
	if err := req.Validate(); err != nil {
		contextSpan.End(DiagnosticErrorInvalidState)
		return interrupt(err)
	}
	contextSpan.End(DiagnosticErrorNone)
	if err := u.budgetRefusal(ctx, *session); err != nil {
		return interrupt(err)
	}
	// The execution's budget: no request past its seconds, requests or
	// dollars (execution_budget.go).
	if err := u.requestRefusal(ctx, *session); err != nil {
		if stop := budgetCause(ctx, err); stop != nil {
			return pauseAtBudget(ctx, u.Store, session, stop, emit)
		}
		return interrupt(err)
	}
	if err := emit(Event{Kind: EventStreamStart, MessageCount: len(session.Messages())}); err != nil {
		return interrupt(err)
	}
	if err := emit(Event{Kind: EventState, State: domain.StatusStreaming}); err != nil {
		return interrupt(err)
	}
	if localCap > 0 && (projection.DroppedMessages > 0 || projection.TurnCompacted) {
		if err := emit(Event{Kind: EventContextCompacted, Compaction: compaction}); err != nil {
			return interrupt(err)
		}
	}
	// ask sends the request once, to req.Model, and records it in the
	// ledger, the receipt and the model's stats whether it finished,
	// failed or was cancelled.
	ask := func(req root.CompletionRequest, route domain.RouteReason) (root.CompletionResult, *usageMeter, error) {
		started := time.Now()
		modelCtx, modelSpan := StartDiagnosticSpan(ctx, u.Diagnostics, DiagnosticActionModel, DiagnosticEvent{Messages: len(req.Messages), Tools: len(req.Tools)})
		modelCtx = WithProviderActivity(modelCtx, func(phase domain.ProviderPhase) { _ = emit(Event{Kind: EventProviderActivity, ProviderPhase: phase}) })
		modelCtx = WithToolCallProgress(modelCtx, func(name string, bytes int) {
			_ = emit(Event{Kind: EventToolCallProgress, ToolCallName: name, ToolCallBytes: bytes})
		})
		modelCtx = WithReasoningProgress(modelCtx, func(bytes int, text string) {
			_ = emit(Event{Kind: EventReasoningProgress, ReasoningBytes: bytes, ReasoningText: text})
		})
		meter := &usageMeter{started: started}
		u.recordReceipt(ctx, *session, domain.ReceiptEntry{Kind: domain.ReceiptRequestStarted, At: started, Model: req.Model, Route: route})
		modelCtx = meter.watch(modelCtx)
		if u.Diagnostics != nil {
			_ = u.Diagnostics.Record(DiagnosticEvent{Stage: DiagnosticProviderStart, SpanID: CurrentDiagnosticSpan(modelCtx)})
		}
		chunks, bytes := 0, 0
		result, err := u.Models.Stream(modelCtx, req, func(delta root.Text) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if _, err := root.NewText(string(delta)); err != nil {
				return err
			}
			meter.mark()
			meter.addText(len(delta))
			draft.WriteString(string(delta))
			chunks++
			bytes += len(delta)
			if u.Diagnostics != nil {
				_ = u.Diagnostics.Record(DiagnosticEvent{Stage: DiagnosticProviderProgress, SpanID: CurrentDiagnosticSpan(modelCtx), Chunks: chunks, Bytes: bytes, ElapsedMilliseconds: time.Since(started).Milliseconds()})
			}
			return emit(Event{Kind: EventTextDelta, Text: delta})
		})
		class := DiagnosticErrorNone
		streamErr := errors.Join(err, ctx.Err())
		if streamErr != nil {
			class = DiagnosticErrorProvider
			if errors.Is(streamErr, context.DeadlineExceeded) {
				class = DiagnosticErrorTimeout
			} else if errors.Is(streamErr, context.Canceled) {
				class = DiagnosticErrorCancelled
			}
		}
		modelSpan.End(class)
		if u.Diagnostics != nil {
			done := DiagnosticEvent{Stage: DiagnosticProviderDone, SpanID: CurrentDiagnosticSpan(modelCtx), Chunks: chunks, Bytes: bytes, ElapsedMilliseconds: time.Since(started).Milliseconds(), ErrorClass: class}
			if usage := result.Usage; usage != nil {
				done.PromptTokens, done.CompletionTokens, done.CachedTokens, done.CacheWriteTokens = usage.PromptTokens, usage.CompletionTokens, usage.CachedTokens, usage.CacheWriteTokens
				done.ReasoningTokens, done.CostUSD = usage.ReasoningTokens, usage.Cost
			}
			_ = u.Diagnostics.Record(done)
		}
		// The request was sent: it reaches the ledger whether it finished, failed
		// or was cancelled, or a cancelled stream the provider billed would
		// escape the cost and max_session_usd.
		sample := u.usageSample(req.Model, result, streamErr, meter)
		u.recordUsage(ctx, *session, sample, emit)
		u.recordReceipt(ctx, *session, domain.ReceiptEntry{Kind: domain.ReceiptRequestEnded, At: time.Now(), Usage: sample, Status: requestStatus(streamErr)})
		u.observeModel(ctx, req.Model, sample, streamErr)
		if streamErr == nil && len(result.Message.ToolCalls) > 0 && u.Diagnostics != nil {
			_ = u.Diagnostics.Record(DiagnosticEvent{Stage: DiagnosticToolRequested, SpanID: CurrentDiagnosticSpan(modelCtx), Chunks: len(result.Message.ToolCalls)})
		}
		return result, meter, err
	}
	route := domain.RouteReason("")
	if ranked != nil {
		route = domain.RouteRanked
		_ = emit(Event{Kind: EventModelRouted, Model: req.Model, Route: route})
	}
	u.sentLocalCut(ctx, *session, localCut, compaction)
	result, meter, err := ask(req, route)
	if localCap > 0 && fallsBack(ctx, err, meter, draft.Len()) {
		if retryCap := localContextRetryCap(err, counted, localCap, u.servedContextCap(model)); retryCap > 0 {
			// The server's own window sizes the launch's later requests,
			// and its count of the refused request corrects the factor.
			// The retry is sized by that count, not by the factor: under a
			// stale saved factor it was compacted to the same factor again,
			// could not fit, and stopped every turn (review, 21 November
			// 2026).
			prompt, window, _ := llamaOverflow(err)
			if served, ok := u.Windows.(ServedWindowPort); ok {
				served.ObserveServedWindow(model, window)
			}
			u.Scale.Observe(model, counted, prompt)
			if refusal := u.budgetRefusal(ctx, *session); refusal != nil {
				return interrupt(errors.Join(err, refusal))
			}
			if refusal := u.requestRefusal(ctx, *session); refusal != nil {
				if stop := budgetCause(ctx, refusal); stop != nil {
					return pauseAtBudget(ctx, u.Store, session, stop, emit)
				}
				return interrupt(errors.Join(err, refusal))
			}
			var fitErr error
			req, projection = retryReq, retryProjection
			asCounted := u
			asCounted.Scale = nil
			uncutCount := RequestTokens(u.Tokens, req.Messages[0], req.Tools, req.Messages[1:])
			req, counted, localCut, fitErr = asCounted.compactLocalRequest(req, messages, &projection, projectionBudget(u.Windows, *session), retryCap, u.Cuts.at(session.ID()))
			if fitErr != nil {
				return interrupt(errors.Join(err, fitErr))
			}
			compaction = nil
			if localCut.Cut {
				req, counted, compaction = asCounted.reportLocalCut(ctx, *session, retryReq, req, uncutCount, counted, retryCap, retryProjection, projection, localCut)
			}
			u.sentLocalCut(ctx, *session, localCut, compaction)
			if err := emit(Event{Kind: EventContextCompacted, Compaction: compaction}); err != nil {
				return interrupt(err)
			}
			result, meter, err = ask(req, domain.RouteRetry)
		}
	}
	// A failure the provider says may pass, before anything reached the
	// person, is asked again of the same model after a wait, each time as
	// another request the budget counts. A routing with another candidate
	// falls back to it instead (19 November 2026: Codex's backend cut a
	// few requests a day with an error, and each ended its execution).
	if len(ranked) < 2 {
		for _, wait := range u.modelRetryWaits() {
			if !transientModelFailure(err) || !fallsBack(ctx, err, meter, draft.Len()) || !waitForRetry(ctx, wait) {
				break
			}
			if refusal := u.budgetRefusal(ctx, *session); refusal != nil {
				return interrupt(errors.Join(err, refusal))
			}
			if refusal := u.requestRefusal(ctx, *session); refusal != nil {
				if stop := budgetCause(ctx, refusal); stop != nil {
					return pauseAtBudget(ctx, u.Store, session, stop, emit)
				}
				return interrupt(errors.Join(err, refusal))
			}
			_ = emit(Event{Kind: EventModelRouted, Model: req.Model, Route: domain.RouteRetry, RouteFrom: req.Model, RouteError: err.Error()})
			result, meter, err = ask(req, domain.RouteRetry)
		}
	}
	switch {
	case ranked == nil || !fallsBack(ctx, err, meter, draft.Len()):
	case len(ranked) == 1:
		err = errors.Join(err, &RouteUnavailableError{Summary: string(req.Model) + " failed and the routing has no other candidate for it"})
	default:
		// The provider failed the request before showing anything: the
		// next candidate takes it, once, as another request the budget
		// counts.
		failed := req.Model
		if refusal := u.budgetRefusal(ctx, *session); refusal != nil {
			return interrupt(errors.Join(err, refusal))
		}
		if refusal := u.requestRefusal(ctx, *session); refusal != nil {
			if stop := budgetCause(ctx, refusal); stop != nil {
				return pauseAtBudget(ctx, u.Store, session, stop, emit)
			}
			return interrupt(errors.Join(err, refusal))
		}
		req.Model = ranked[1].Model
		_ = emit(Event{Kind: EventModelRouted, Model: req.Model, Route: domain.RouteFallback, RouteFrom: failed, RouteError: err.Error()})
		result, _, err = ask(req, domain.RouteFallback)
	}
	if err != nil {
		return interrupt(err)
	}
	if err := ctx.Err(); err != nil {
		return interrupt(err)
	}
	if u.Scale != nil && result.Usage != nil && counted > 0 {
		u.Scale.Observe(req.Model, counted, result.Usage.PromptTokens)
	}
	if u.Calibration != nil && result.Usage != nil && result.RequestBytes > 0 {
		// A measurement that cannot be saved is only one sample lost.
		_ = u.Calibration.Observe(context.WithoutCancel(ctx), req.Model, result.RequestBytes, result.Usage.PromptTokens)
	}
	next := *session
	result.Message = applyCorrections(&next, result.Message, tools)
	if err := next.CompleteAssistantWithin(result, u.turnLimit()); err != nil {
		// CompleteAssistant can deliberately pause at the call limit: the
		// answer is kept with its calls answered as not run, so the person
		// sees it in the transcript instead of a dropped draft.
		if next.Status() == domain.StatusInterrupted {
			if saveErr := u.Store.Save(context.WithoutCancel(ctx), next); saveErr != nil {
				return errors.Join(err, saveErr)
			}
			*session = next
			return errors.Join(err, emitSession(session, emit), emit(Event{Kind: EventState, State: next.Status()}))
		}
		return interrupt(err)
	}
	if err := u.Store.Save(ctx, next); err != nil {
		return err
	}
	*session = next
	// The calls as the model asked for them, before any is refused: a call
	// refused at the head still has its request line, with its arguments,
	// before its outcome (until 30 November 2026 the first refused call of
	// an answer had only tool.completed, issue #266).
	requested := session.Export().Activity
	// Reject only at the head: tool results must retain model order. Decision
	// resolution must apply this lookup again as later calls reach the head.
	if err := rejectUnknown(ctx, session, u.admission(), func(Event) error { return nil }); err != nil {
		return err
	}
	if err := emitSession(session, emit); err != nil {
		return err
	}
	// Export clones outcomes as well as slices so callbacks cannot alter history.
	activity := session.Export().Activity
	for _, call := range result.Message.ToolCalls {
		for _, record := range activity {
			if record.Call.ID != call.ID {
				continue
			}
			if record.Outcome != nil {
				if before, asked := activityOf(requested, call.ID); asked && before.Outcome == nil {
					if err := emit(Event{Kind: EventToolActivity, Tool: before}); err != nil {
						return err
					}
				}
			}
			if err := emit(Event{Kind: EventToolActivity, Tool: record}); err != nil {
				return err
			}
			break
		}
	}
	return emit(Event{Kind: EventState, State: session.Status(), Usage: result.Usage})
}

// activityOf is the record of one call among the session's activity.
func activityOf(activity []domain.PendingTool, id root.ToolCallID) (domain.PendingTool, bool) {
	for _, record := range activity {
		if record.Call.ID == id {
			return record, true
		}
	}
	return domain.PendingTool{}, false
}
