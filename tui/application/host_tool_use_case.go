package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// HostToolUseCase provides discovery, session recovery and session bookkeeping. Invocation
// wrappers are resolved separately and always use the target plugin's policy.
type HostToolUseCase struct {
	Skills PluginSkillPort
	Labels SessionLabelsPort
	// Repairs serves axlr_request_repair and axlr_repair_status; nil means
	// the console does not offer self-repair.
	Repairs RepairRequestPort
	// Judge serves axlr_judge; nil means Jev is not enabled.
	Judge JudgementPort
	// Windows bounds an axlr_history page to the projection's tool result
	// budget for the session's model; nil keeps MaxHistoryReadBytes.
	Windows ModelContextWindowPort
	// Memory serves axlr_remember; nil without KMP.
	Memory RememberPort
	// Recall serves axlr_recall; nil without KMP.
	Recall RecallPort
	// Forge keeps the workspace's forged tools, which Tools runs as
	// local_exec after Validation checks their arguments; nil offers none.
	Forge      ForgedToolsPort
	Tools      ToolExecutionPort
	Validation ToolArgumentValidationPort
	// Logs serves axlr_logs; nil means the console keeps no app log.
	Logs AppLogPort
	// Catalog serves axlr_catalog and axlr_install_tool with Forge; nil
	// offers neither.
	Catalog CatalogPort
	// Publisher serves axlr_publish_tool; nil offers it not.
	Publisher ToolPublisherPort
	// Deliverables serves axlr_deliver; nil offers it not.
	Deliverables DeliverablesPort
}

// historyPageLimit is the largest encoded axlr_history page that the
// projection of the session's model keeps whole: its budget, or the compact
// one when a compact ceremony step is running, as the continuation sizes it.
func (u HostToolUseCase) historyPageLimit(session domain.Session) int {
	if u.Windows == nil {
		return MaxHistoryReadBytes
	}
	budget := u.Windows.ContextBudget(sessionModel(session))
	if _, _, compact := compactRun(session); compact {
		budget = budget.Smaller(domain.CompactContextBudget())
	}
	return min(MaxHistoryReadBytes, budget.ToolResultBytes())
}

func (u HostToolUseCase) Execute(ctx context.Context, session domain.Session, identity domain.ToolIdentity, arguments root.JSONValue) (domain.ToolOutcome, error) {
	if err := ctx.Err(); err != nil {
		return domain.ToolOutcome{}, err
	}
	if err := identity.Validate(); err != nil {
		return hostFailure(err), nil
	}
	if identity.Kind != domain.ToolKindHost {
		return hostFailure(errors.New("not a host tool")), nil
	}
	if identity.LocalOperation == domain.HostOperationRunTool {
		// The runtime's envelope is the result, as for local_exec.
		return u.hostRun(ctx, session, arguments)
	}
	// The other host tools take no why, but a model told to give its writes
	// and commands one gives it here too: on 16 October 2026
	// claude-haiku-5.5 sent axlr_forge_tool a why on every registration and
	// the strict decoding refused them all. It is dropped, not refused.
	arguments = StripWhy(arguments)
	var result any
	var err error
	switch identity.LocalOperation {
	case domain.HostOperationTools:
		var forged []ForgedTool
		if u.Forge != nil {
			workspace := string(session.Export().Workspace)
			forged, err = u.Forge.List(ctx, workspace)
			if err == nil {
				forged = markBrokenForged(ctx, u.Forge, workspace, forged)
			}
		}
		if err == nil {
			result, err = hostDiscover(discoverySnapshot(session), forged, arguments)
			if withheld := withheldTool(session, arguments); err != nil && withheld != "" {
				err = fmt.Errorf("%s is not available in this session: its policy or work mode leaves it out, and asking again will not change that; call axlr_tools with query to see what is available", withheld)
			}
		}
	case domain.HostOperationForgeTool:
		result, err = u.hostForge(ctx, session, arguments)
	case domain.HostOperationRemoveTool:
		result, err = u.hostRemove(ctx, session, arguments)
	case domain.HostOperationCatalog:
		result, err = u.hostCatalog(ctx, session, arguments)
	case domain.HostOperationInstallTool:
		result, err = u.hostInstall(ctx, session, arguments)
	case domain.HostOperationPublishTool:
		result, err = u.hostPublish(ctx, session, arguments)
	case domain.HostOperationDeliver:
		result, err = u.hostDeliver(ctx, session, arguments)
	case domain.HostOperationHistory:
		result, err = hostHistory(session.Messages(), arguments, u.historyPageLimit(session))
	case domain.HostOperationSkill:
		result, err = u.readSkill(ctx, arguments)
	case domain.HostOperationSession:
		result, err = u.sessionContext(ctx, session, arguments)
	case domain.HostOperationStepDone:
		err = errors.New("ceremony steps are handled by the ceremony driver")
	case domain.HostOperationRequestRepair, domain.HostOperationRepairStatus, domain.HostOperationRequestImprovement:
		if u.Repairs == nil {
			err = errors.New("self-repair and self-improvement are not available in this console: they need MADE prepared and a repair repository configured")
			break
		}
		switch identity.LocalOperation {
		case domain.HostOperationRequestRepair:
			result, err = u.Repairs.Request(ctx, session, arguments)
		case domain.HostOperationRequestImprovement:
			result, err = u.Repairs.RequestImprovement(ctx, session, arguments)
		default:
			result, err = u.Repairs.Status(ctx, session, arguments)
		}
	case domain.HostOperationRemember:
		result, err = u.hostRemember(ctx, session, arguments)
	case domain.HostOperationRecall:
		result, err = u.hostRecall(ctx, session, arguments)
	case domain.HostOperationLogs:
		result, err = hostLogs(ctx, u.Logs, arguments)
	case domain.HostOperationJudge:
		if session.KeepsRequestsOnHost() {
			err = errors.New("Jev is off for this execution: its routing allows no remote provider, and Jev answers off this machine")
			break
		}
		if u.Judge == nil {
			err = errors.New("Jev is not enabled in this console")
			break
		}
		result, err = hostJudge(ctx, u.Judge, arguments)
	default:
		err = errors.New("invocation bridge must resolve and approve its exact plugin target")
	}
	if err != nil {
		return hostFailure(err), nil
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return hostFailure(err), nil
	}
	if len(encoded) > MaxHostResultBytes {
		return hostFailure(fmt.Errorf("host result exceeds %d bytes; use a narrower query or smaller page", MaxHostResultBytes)), nil
	}
	return domain.ToolOutcome{Content: root.Text(encoded)}, nil
}

func hostFailure(err error) domain.ToolOutcome {
	text := err.Error()
	// Snapshot aliases and hostile argument names can be large. Error outcomes
	// are bounded as well as successful host results.
	if len(text) > 1024 {
		text = text[:1024]
	}
	encoded, _ := json.Marshal(map[string]string{"error": text})
	return domain.ToolOutcome{Content: root.Text(encoded), IsError: true}
}
