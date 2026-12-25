package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/adapters/contract"
	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
	"github.com/underpass-ai/AXLR/tui/dto"
)

// Exit codes of --exec: the turn finished, or it waits for a decision the
// run was not allowed to take (the session keeps the pending call for
// --session, or for the console).
const (
	execCompleted     = 0
	execFailed        = 1
	execNeedsDecision = 3
	approveNone       = "none"
	approveLocal      = "local"
	approveAll        = "all"
)

// execOutput is where --exec writes the answer or its JSON events.
var execOutput io.Writer = os.Stdout

// execPolicy is what a run without a person may approve beyond the
// settings' own rules: local tools (reads, writes and commands in the
// workspace, and the forged tools that are approved as they are), or
// every tool. The destructive list keeps its decision either way.
type execPolicy struct {
	next  application.ToolApprovalPolicyPort
	level string
}

func (p execPolicy) AutoApproves(id domain.ToolIdentity) bool {
	switch {
	case p.level == approveAll:
		return true
	case p.level == approveLocal && id.Kind == domain.ToolKindLocal:
		return true
	}
	return p.next != nil && p.next.AutoApproves(id)
}

func (p execPolicy) PrivateTmp() bool {
	private, ok := p.next.(application.PrivateTmpPort)
	return ok && private.PrivateTmp()
}

func (p execPolicy) AlwaysAsk() []string {
	if always, ok := p.next.(application.AlwaysAskPort); ok {
		return always.AlwaysAsk()
	}
	return nil
}

// readExecPolicy reads the policy file of --policy: the contract's object,
// bare or wrapped as {"policy": {...}}.
func readExecPolicy(path string) (domain.ExecutionPolicy, error) {
	data, err := readExecFile("--policy", path, contract.MaxExecutionPolicyBytes)
	if err != nil {
		return domain.ExecutionPolicy{}, err
	}
	policy, err := contract.ParseExecutionPolicy(data)
	if err != nil {
		return domain.ExecutionPolicy{}, fmt.Errorf("--policy %s: %w", path, err)
	}
	return policy, nil
}

// readExecBudget reads the budget file of --budget: the contract's object,
// bare or wrapped as {"budget": {...}}.
func readExecBudget(path string) (domain.ExecutionBudget, error) {
	data, err := readExecFile("--budget", path, contract.MaxExecutionObjectBytes)
	if err != nil {
		return domain.ExecutionBudget{}, err
	}
	budget, err := contract.ParseExecutionBudget(data)
	if err != nil {
		return domain.ExecutionBudget{}, fmt.Errorf("--budget %s: %w", path, err)
	}
	return budget, nil
}

// readExecSandbox reads the sandbox file of --sandbox: the contract's
// object, bare or wrapped as {"sandbox": {...}}.
func readExecSandbox(path string) (domain.ExecutionSandbox, error) {
	data, err := readExecFile("--sandbox", path, contract.MaxExecutionSandboxBytes)
	if err != nil {
		return domain.ExecutionSandbox{}, err
	}
	sandbox, err := contract.ParseExecutionSandbox(data)
	if err != nil {
		return domain.ExecutionSandbox{}, fmt.Errorf("--sandbox %s: %w", path, err)
	}
	return sandbox, nil
}

// readExecRouting reads the routing file of --routing: the contract's
// object, bare or wrapped as {"routing": {...}}.
func readExecRouting(path string) (domain.ExecutionRouting, error) {
	data, err := readExecFile("--routing", path, contract.MaxExecutionObjectBytes)
	if err != nil {
		return domain.ExecutionRouting{}, err
	}
	routing, err := contract.ParseExecutionRouting(data)
	if err != nil {
		return domain.ExecutionRouting{}, fmt.Errorf("--routing %s: %w", path, err)
	}
	return routing, nil
}

// execRoutingLine says on stderr how the run routes its requests.
func execRoutingLine(routing domain.ExecutionRouting) string {
	candidates := make([]string, 0, len(routing.Candidates()))
	for _, candidate := range routing.Candidates() {
		candidates = append(candidates, string(candidate))
	}
	line := fmt.Sprintf("routing %s among %s", routing.Objective(), strings.Join(candidates, ", "))
	if !routing.AllowsRemote() {
		line += "; remote providers not allowed"
	}
	if tokens := routing.MaxContextTokens(); tokens > 0 {
		line += fmt.Sprintf("; max_context_tokens %d", tokens)
	}
	if usd := routing.MaxRequestUSD(); usd > 0 {
		line += fmt.Sprintf("; max_request_usd %g", usd)
	}
	return line
}

// readExecSkills reads the skills file of --skills: the contract's list
// of pins, bare or wrapped as {"skills": [...]}.
func readExecSkills(path string) ([]application.SkillRequest, error) {
	data, err := readExecFile("--skills", path, contract.MaxExecutionSkillsBytes)
	if err != nil {
		return nil, err
	}
	wire, err := contract.ParseExecutionSkills(data)
	if err != nil {
		return nil, fmt.Errorf("--skills %s: %w", path, err)
	}
	requests := make([]application.SkillRequest, 0, len(wire))
	for _, pin := range wire {
		requests = append(requests, application.SkillRequest{Catalog: pin.Catalog, Name: pin.Name, Version: pin.Version})
	}
	return requests, nil
}

// checkPinnedSkills says which catalog skills the execution reads, or why
// a pin cannot be served: its version removed, or reinstalled from another
// bundle.
func checkPinnedSkills(ctx context.Context, installed application.InstalledSkillsPort, skills domain.ExecutionSkills) (string, error) {
	have, err := installed.List(ctx)
	if err != nil {
		return "", err
	}
	names := make([]string, 0, len(skills.Pins))
	for _, pin := range skills.Pins {
		found := false
		for _, skill := range have {
			if skill.Catalog == pin.Catalog && skill.Name == pin.Name && skill.Version == pin.Version {
				if skill.BundleSHA256 != pin.BundleSHA256 {
					return "", fmt.Errorf("%w: %s %s of catalog %s was reinstalled from another bundle", domain.ErrSkillsUnavailable, pin.Name, pin.Version, pin.Catalog)
				}
				found = true
			}
		}
		if !found {
			return "", fmt.Errorf("%w: %s %s of catalog %s is no longer installed", domain.ErrSkillsUnavailable, pin.Name, pin.Version, pin.Catalog)
		}
		names = append(names, pin.Catalog+"/"+pin.Name+"@"+pin.Version)
	}
	if len(names) == 0 {
		return "skills pinned: none (no catalog skill)", nil
	}
	return "skills pinned: " + strings.Join(names, ", "), nil
}

// readExecCorrelation reads the correlation file of --correlation: the
// contract's object, bare or wrapped as {"correlation": {...}}.
func readExecCorrelation(path string) (domain.ExecutionCorrelation, error) {
	data, err := readExecFile("--correlation", path, contract.MaxExecutionObjectBytes)
	if err != nil {
		return domain.ExecutionCorrelation{}, err
	}
	correlation, err := contract.ParseExecutionCorrelation(data)
	if err != nil {
		return domain.ExecutionCorrelation{}, fmt.Errorf("--correlation %s: %w", path, err)
	}
	return correlation, nil
}

// readExecFile reads one of the run's JSON files, at most limit bytes.
func readExecFile(flag, path string, limit int) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", flag, err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", flag, err)
	}
	return data, nil
}

// execModes are the work modes a run may take: the ones that only tailor
// tool policy. The ceremony modes need the console's cards.
func execMode(raw string) (domain.WorkMode, error) {
	if raw == "" {
		return domain.ModeNormal, nil
	}
	mode, err := domain.ParseWorkMode(raw)
	if err != nil {
		return "", err
	}
	switch mode {
	case domain.ModeNormal, domain.ModeReview, domain.ModeWriter, domain.ModeResearch:
		return mode, nil
	}
	return "", fmt.Errorf("--mode %s needs the console; --exec takes normal, review, writer or research", mode)
}

// execEvent is one line of --json: what the turn did, in order. The last
// line, result, carries the execution's result (docs/runtime-contract.md):
// a program reads it without reading the lines before. Every line carries
// the execution's correlation when the run has one.
type execEvent struct {
	Type        string                    `json:"type"`
	Session     string                    `json:"session,omitempty"`
	Text        string                    `json:"text,omitempty"`
	Tool        string                    `json:"tool,omitempty"`
	Call        string                    `json:"call_id,omitempty"`
	Arguments   json.RawMessage           `json:"arguments,omitempty"`
	PluginTool  string                    `json:"plugin_tool,omitempty"`
	Corrects    string                    `json:"corrects,omitempty"`
	Decision    string                    `json:"decision,omitempty"`
	Status      string                    `json:"status,omitempty"`
	Reason      string                    `json:"reason,omitempty"`
	Error       string                    `json:"error,omitempty"`
	Model       string                    `json:"model,omitempty"`
	Route       string                    `json:"route,omitempty"`
	From        string                    `json:"from,omitempty"`
	Artifact    *dto.ExecutionArtifact    `json:"artifact,omitempty"`
	Compaction  *dto.ContextCompaction    `json:"compaction,omitempty"`
	Receipt     *dto.ExecutionReceipt     `json:"receipt,omitempty"`
	Result      *dto.ExecutionResult      `json:"result,omitempty"`
	Correlation *dto.ExecutionCorrelation `json:"correlation,omitempty"`
}

// execCorrelationOf is the session's correlation on the wire, nil without.
func execCorrelationOf(session domain.Session) *dto.ExecutionCorrelation {
	correlation, has := session.Correlation()
	if !has {
		return nil
	}
	wire := contract.ExecutionCorrelation(correlation)
	return &wire
}

// execLedgers reads the sessions' ledgers and receipt journals for the
// result and the receipt: the session store.
type execLedgers interface {
	application.SessionUsagePort
	application.SessionReceiptPort
}

// execStep is the first step of a run: the prompt's turn, or the decision
// on the session's pending call. Past the context cap, every later step is
// the successor's turn with the capped prompt.
type execStep func(context.Context, *domain.Session, func(application.Event) error) error

// execTurn runs one prompt to its end without a person: the turn, the
// approvals the policy allows, and past the context cap the successor's
// turn, as the console continues it. It returns the session the turn ended
// in and the exit code.
func execTurn(ctx context.Context, start application.StartTurnUseCase, agent application.AgentTurnUseCase, usage execLedgers, session domain.Session, prompt string, steer *execSteerFile, asJSON bool, out, stderr io.Writer) (domain.Session, int) {
	text, err := root.NewText(prompt)
	if err != nil || text == "" {
		fmt.Fprintln(stderr, "axlr-tui: --exec needs a prompt")
		return session, execFailed
	}
	first := func(ctx context.Context, s *domain.Session, emit func(application.Event) error) error {
		return start.Execute(ctx, s, text, emit)
	}
	return execLoop(ctx, first, start, agent, usage, session, steer, asJSON, out, stderr)
}

// execDecision decides the pending call a run left in a saved session, as
// the console's card would, and runs the turn to its end. Only the first
// pending call can be decided; --call names it to make sure it is the one.
func execDecision(ctx context.Context, resolve application.ResolveToolUseCase, start application.StartTurnUseCase, agent application.AgentTurnUseCase, usage execLedgers, session domain.Session, call string, decision domain.ToolDecision, steer *execSteerFile, asJSON bool, out, stderr io.Writer) (domain.Session, int) {
	pending := session.Pending()
	if len(pending) == 0 {
		fmt.Fprintf(stderr, "axlr-tui: session %s has no pending call to decide\n", session.ID())
		return session, execFailed
	}
	if call != "" && string(pending[0].Call.ID) != call {
		fmt.Fprintf(stderr, "axlr-tui: the pending call of %s is %s (%s), not %s\n", session.ID(), pending[0].Call.Name, pending[0].Call.ID, call)
		return session, execFailed
	}
	id := pending[0].Call.ID
	first := func(ctx context.Context, s *domain.Session, emit func(application.Event) error) error {
		if s.Status() == domain.StatusInterrupted {
			if err := s.ResumePending(); err != nil {
				return err
			}
		}
		return resolve.Execute(ctx, s, id, decision, emit)
	}
	return execLoop(ctx, first, start, agent, usage, session, steer, asJSON, out, stderr)
}

// execLoop drives one execution: its first step, then the agent's loop until
// an answer or a decision, and past the context cap the successor's turn.
// What a person writes to --steer-file while it works goes to the model
// between steps; written after the last step, it gets one more turn. It
// ends by writing the result and returns the session the execution ended
// in and the exit code.
func execLoop(ctx context.Context, first execStep, start application.StartTurnUseCase, agent application.AgentTurnUseCase, usage execLedgers, session domain.Session, steer *execSteerFile, asJSON bool, out, stderr io.Writer) (domain.Session, int) {
	encoder := json.NewEncoder(out)
	correlation := execCorrelationOf(session)
	write := func(event execEvent) {
		if asJSON {
			event.Correlation = correlation
			_ = encoder.Encode(event)
		}
	}
	// spoke says that text has been written since the last break: the next
	// answer of the run (a tool step's, Jev's follow-up) starts a paragraph.
	// On 25 December 2026 "1" and "I already said 1" read "1I already said 1".
	spoke, answered := false, false
	emit := func(e application.Event) error {
		switch e.Kind {
		case application.EventStreamStart:
			answered = spoke
		case application.EventTextDelta:
			if asJSON {
				write(execEvent{Type: "text", Text: string(e.Text)})
			} else {
				if answered {
					_, _ = io.WriteString(out, "\n\n")
				}
				_, _ = io.WriteString(out, string(e.Text))
			}
			spoke, answered = true, false
		case application.EventModelRouted:
			// The routing chose the request's model: the one it ranked
			// first, or the next after the first failed; or a request
			// that failed in passing goes to the same model again.
			switch e.Route {
			case domain.RouteFallback:
				fmt.Fprintf(stderr, "axlr-tui: %s failed (%s); the request goes to %s\n", e.RouteFrom, e.RouteError, e.Model)
			case domain.RouteRetry:
				fmt.Fprintf(stderr, "axlr-tui: %s failed (%s); asking it again\n", e.RouteFrom, e.RouteError)
			}
			write(execEvent{Type: "model.routed", Session: string(session.ID()), Model: string(e.Model), Route: string(e.Route), From: string(e.RouteFrom), Error: e.RouteError})
		case application.EventFinalCheck:
			// How Jev's final check of the answer ended, a skip with its
			// reason: one never runs unseen (issue #315).
			check := e.FinalCheck
			write(execEvent{Type: "jev.final_check", Session: string(session.ID()), Status: string(check.Status), Reason: check.Reason, Error: check.Error})
		case application.EventContextCompacted:
			// A local model's request was cut to fit its window: what it
			// shortened, once per cut, not on the requests that send the
			// cut again (issue #311).
			if e.Compaction != nil {
				wire := contract.ContextCompaction(*e.Compaction)
				write(execEvent{Type: "context.compacted", Session: string(session.ID()), Compaction: &wire})
			}
		case application.EventReasoningProgress:
			if e.ReasoningText != "" {
				write(execEvent{Type: "reasoning", Text: e.ReasoningText})
			}
		case application.EventToolActivity:
			event := execToolEvent(e.Tool, session.ToolSnapshot())
			if event.Type == "tool.requested" {
				// The refused call this one was corrected from (issue #325).
				event.Corrects = string(session.Corrections()[e.Tool.Call.ID].Of)
			}
			write(event)
			if artifact, delivered := domain.ArtifactOf(session.ID(), e.Tool); delivered {
				wire := contract.ExecutionArtifact(artifact)
				write(execEvent{Type: "artifact", Session: string(session.ID()), Call: string(e.Tool.Call.ID), Artifact: &wire})
			}
		}
		return nil
	}
	if steer != nil {
		steer.taken = func(text root.Text) {
			write(execEvent{Type: "steered", Session: string(session.ID()), Text: string(text)})
		}
		ctx = application.WithSteer(ctx, steer)
	}
	var err error
	var predecessors []domain.SessionID
	var spanned []domain.Session
	step, announced := first, false
	asked := func(text root.Text) func(context.Context, *domain.Session, func(application.Event) error) error {
		return func(ctx context.Context, s *domain.Session, emit func(application.Event) error) error {
			return start.Execute(ctx, s, text, emit)
		}
	}
	for successors := 0; ; {
		if !announced {
			fmt.Fprintln(stderr, "axlr-tui: session", session.ID())
			write(execEvent{Type: "session", Session: string(session.ID())})
			announced = true
		}
		err = step(ctx, &session, emit)
		if err == nil && (session.Status() == domain.StatusStreaming || session.Status() == domain.StatusApproval) {
			err = agent.Execute(ctx, &session, emit)
		}
		if capped, ok := application.IsContextCap(err); ok {
			if successors == domain.MaxContinuations {
				err = errors.New("the prompt kept reaching the context cap in successor sessions")
				break
			}
			fmt.Fprintln(stderr, "axlr-tui:", capped.Error())
			write(execEvent{Type: "session.continued", Session: string(capped.Successor.ID())})
			predecessors = append(predecessors, session.ID())
			spanned = append(spanned, session)
			session = capped.Successor
			correlation = execCorrelationOf(session)
			text, textErr := root.NewText(capped.Prompt)
			if textErr != nil {
				err = textErr
				break
			}
			step, announced = asked(text), false
			successors++
			continue
		}
		if err != nil || domain.NewExecutionResult(session, nil).Status != domain.ExecutionCompleted {
			break
		}
		// A message that came after the last step: the run answers it
		// before it ends, in a successor too when it reaches the cap
		// (until 25 December 2026 the run failed there).
		text, ok := steer.Take()
		if !ok {
			break
		}
		step, successors = asked(text), 0
	}
	if !asJSON {
		_, _ = io.WriteString(out, "\n")
	}
	result := domain.NewExecutionResult(session, err)
	if result.Status == domain.ExecutionCompleted {
		if status, why := backgroundWorkOf(ctx); status != "" {
			// The plans the run started did not do their work, cut off
			// with this process or ended short (issue #292).
			result.Status, result.Error = status, why
		}
	}
	if notice := unkeptSession(session, err); notice != "" {
		result.Warnings = append(result.Warnings, notice)
		fmt.Fprintln(stderr, "axlr-tui:", notice)
	}
	if refused := judgeOf(ctx).Refused(); refused != nil {
		notice := application.JudgeUnavailableNotice(refused)
		result.Warnings = append(result.Warnings, notice)
		fmt.Fprintln(stderr, "axlr-tui:", notice)
	}
	result.Spanned(predecessors...)
	result.Delivered(spanned...)
	read := make([]domain.ReceiptSession, 0, len(spanned)+1)
	for _, each := range append(spanned, session) {
		entry := domain.ReceiptSession{Session: each}
		if usage != nil {
			if ledger, loadErr := usage.LoadUsage(context.WithoutCancel(ctx), each.ID()); loadErr == nil {
				result.AddUsage(ledger)
				entry.Ledger = ledger
			}
			entry.Entries, _ = usage.LoadReceipt(context.WithoutCancel(ctx), each.ID())
			result.AddJev(entry.Entries)
		}
		read = append(read, entry)
	}
	if notice := result.UncountedCost(session); notice != "" {
		result.Warnings = append(result.Warnings, notice)
		fmt.Fprintln(stderr, "axlr-tui:", notice)
	}
	wire := contract.ExecutionResult(result)
	receipt := contract.ExecutionReceipt(domain.NewExecutionReceipt(result, read))
	code := execFailed
	switch result.Status {
	case domain.ExecutionCompleted:
		code = execCompleted
		write(execEvent{Type: "completed", Session: string(session.ID()), Status: string(session.Status())})
	case domain.ExecutionNeedsDecision:
		code = execNeedsDecision
		call := *result.Pending
		fmt.Fprintf(stderr, "axlr-tui: %s waits for a decision on %s (%s); continue with --session %s in the console, decide it with --session %s --decide approve, or allow it with --approve\n", session.ID(), call.Name, call.ID, session.ID(), session.ID())
		write(execEvent{Type: "decision.required", Session: string(session.ID()), Tool: string(call.Name), Call: string(call.ID), Status: string(session.Status())})
	case domain.ExecutionBudgetExceeded:
		// The budget ended the run outside the model: exit 1, the session
		// kept as it stands for a run under a new budget.
		fmt.Fprintf(stderr, "axlr-tui: %s: %s; continue with --session %s under a new --budget\n", session.ID(), result.Error, session.ID())
		write(execEvent{Type: "failed", Session: string(session.ID()), Error: result.Error, Status: string(session.Status())})
	default:
		fmt.Fprintln(stderr, "axlr-tui:", result.Error)
		write(execEvent{Type: "failed", Session: string(session.ID()), Error: result.Error})
	}
	write(execEvent{Type: "receipt", Session: string(session.ID()), Receipt: &receipt})
	write(execEvent{Type: "result", Session: string(session.ID()), Result: &wire})
	return session, code
}

// unkeptSession says that the session a failed run names opens nothing: the
// store discards one without a message. Seen on 25 December 2026, when MADE
// did not start.
func unkeptSession(session domain.Session, err error) string {
	if err == nil || len(session.Export().Messages) > 0 {
		return ""
	}
	return "the run failed before its first message, so session " + string(session.ID()) + " was not kept: run the prompt again"
}
