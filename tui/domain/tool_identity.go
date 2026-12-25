package domain

import (
	"errors"

	axlr "github.com/underpass-ai/AXLR/domain"
)

// ToolIdentity identifies exactly one local, host, or registered plugin operation.
type ToolIdentity struct {
	Kind           string
	LocalOperation string
	Plugin         axlr.PluginRef
}

const (
	ToolKindLocal         = "local"
	ToolKindPlugin        = "plugin"
	ToolKindHost          = "host"
	HostOperationTools    = "tools"
	HostOperationCallTool = "call_tool"
	HostOperationHistory  = "history"
	HostOperationSkill    = "skill"
	HostOperationSession  = "session"
	// HostOperationStepDone hands the current ceremony step's result to the
	// console, which checks it and advances MADE.
	HostOperationStepDone = "step_done"
	// HostOperationRequestRepair asks the console to repair AXLR itself in a
	// separate session, with evidence the console validates before starting.
	HostOperationRequestRepair = "request_repair"
	// HostOperationRepairStatus reads the repairs linked to this session.
	HostOperationRepairStatus = "repair_status"
	// HostOperationRequestImprovement asks the console to improve AXLR
	// itself in a separate session, with cited calls it validates first.
	HostOperationRequestImprovement = "request_improvement"
	// HostOperationJudge asks TypeSafe Jev, an external judgement model, one
	// question; offered only when settings enable it.
	HostOperationJudge = "judge"
	// HostOperationRemember records one memory in KMP in one call; it is
	// judged and approved as the kmp_write_memory it performs.
	HostOperationRemember = "remember"
	// HostOperationRecall reads KMP memory in one call: a wake, a question
	// or a span of history under an about; read-only.
	HostOperationRecall = "recall"
	// HostOperationForgeTool writes a workspace tool the model designs at
	// runtime; it is judged and approved as the local write it performs.
	HostOperationForgeTool = "forge_tool"
	// HostOperationRunTool runs a forged tool; it is judged and approved as
	// the local exec it performs.
	HostOperationRunTool = "run_tool"
	// HostOperationRemoveTool unregisters a forged tool and deletes its
	// files; it is judged and approved as the local write it performs.
	HostOperationRemoveTool = "remove_tool"
	// HostOperationLogs reads the console's own log; read-only.
	HostOperationLogs = "logs"
	// HostOperationCatalog searches and describes the pre-forged tools of
	// the configured catalogs from their cached signed indexes; read-only.
	HostOperationCatalog = "catalog"
	// HostOperationInstallTool installs a catalog tool as a forged tool of
	// the workspace; it is judged and approved as the local write it
	// performs.
	HostOperationInstallTool = "install_tool"
	// HostOperationPublishTool uploads a tool forged in this workspace to a
	// catalog's registry, signed with the console's client key; it always
	// waits for the person's card, autonomy included.
	HostOperationPublishTool = "publish_tool"
	// HostOperationDeliver hands a deliverable to the control plane: a
	// workspace file as it is (a read) or inline content written under the
	// deliverables folder (a write); policy, mode and approval judge it as
	// the one or the other.
	HostOperationDeliver = "deliver"
	// HostOperationCorrectCall corrects a refused call's arguments; the
	// console turns it into the corrected call before it is judged, so the
	// operation itself never runs.
	HostOperationCorrectCall = "correct_call"
)

func NewLocalToolIdentity(operation string) (ToolIdentity, error) {
	id := ToolIdentity{Kind: ToolKindLocal, LocalOperation: operation}
	return id, id.Validate()
}
func NewPluginToolIdentity(ref axlr.PluginRef) (ToolIdentity, error) {
	id := ToolIdentity{Kind: ToolKindPlugin, Plugin: ref}
	return id, id.Validate()
}
func NewHostToolIdentity(operation string) (ToolIdentity, error) {
	id := ToolIdentity{Kind: ToolKindHost, LocalOperation: operation}
	return id, id.Validate()
}
func (id ToolIdentity) Validate() error {
	switch id.Kind {
	case ToolKindHost:
		if id.Plugin != (axlr.PluginRef{}) {
			return errors.New("host identity cannot include plugin")
		}
		switch id.LocalOperation {
		case HostOperationTools, HostOperationCallTool, HostOperationHistory, HostOperationSkill, HostOperationSession, HostOperationStepDone, HostOperationRequestRepair, HostOperationRepairStatus, HostOperationRequestImprovement, HostOperationJudge, HostOperationRemember, HostOperationRecall, HostOperationForgeTool, HostOperationRunTool, HostOperationRemoveTool, HostOperationLogs, HostOperationCatalog, HostOperationInstallTool, HostOperationPublishTool, HostOperationDeliver, HostOperationCorrectCall:
			return nil
		}
	case ToolKindLocal:
		if id.Plugin != (axlr.PluginRef{}) {
			return errors.New("local identity cannot include plugin")
		}
		switch id.LocalOperation {
		case "read", "write", "edit", "exec", "search", "list":
			return nil
		}
	case ToolKindPlugin:
		if id.LocalOperation != "" {
			return errors.New("plugin identity cannot include local operation")
		}
		if _, err := axlr.NewPluginID(string(id.Plugin.PluginID)); err != nil {
			return err
		}
		_, err := axlr.NewPluginToolName(string(id.Plugin.ToolName))
		return err
	}
	return errors.New("invalid tool identity")
}
