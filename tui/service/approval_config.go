package service

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// ApprovalConfig is the service's approval policy: what runs without an
// approver. Whatever it does not name is manual.
type ApprovalConfig struct {
	// Plugins is the mode of every tool of one plugin, by its ID.
	Plugins map[string]domain.ApprovalMode `json:"plugins,omitempty"`
	// LocalTools is the mode of one local tool, by its name.
	LocalTools map[string]domain.ApprovalMode `json:"local_tools,omitempty"`
	// AllowLocalEffects must be true for local_exec, local_write or
	// local_edit to be auto: with it, whoever may prompt the service
	// changes the workspace with nobody deciding.
	AllowLocalEffects bool `json:"allow_local_effects,omitempty"`
}

// localToolEffects are the local tools a policy can name; true for the ones
// that change something.
var localToolEffects = map[string]bool{"local_read": false, "local_search": false, "local_list": false, "local_write": true, "local_edit": true, "local_exec": true}

func (a ApprovalConfig) validate(plugins []string) error {
	for id, mode := range a.Plugins {
		if !slices.Contains(plugins, id) {
			return fmt.Errorf("approvals.plugins: %q is not kmp or made; a server of mcp_servers has its own approval", id)
		}
		if mode.Validate() != nil {
			return fmt.Errorf("approvals.plugins: %s must be manual or auto", id)
		}
	}
	for name, mode := range a.LocalTools {
		effects, known := localToolEffects[name]
		if !known {
			return fmt.Errorf("approvals.local_tools: %q is not a local tool", name)
		}
		if mode.Validate() != nil {
			return fmt.Errorf("approvals.local_tools: %s must be manual or auto", name)
		}
		if effects && mode == domain.ApprovalAuto && !a.AllowLocalEffects {
			return errors.New("approvals.local_tools: " + name + " cannot be auto without allow_local_effects")
		}
	}
	return nil
}

// plugin is one plugin's mode, manual unless named.
func (a ApprovalConfig) plugin(id root.PluginID) domain.ApprovalMode {
	if mode := a.Plugins[string(id)]; mode != "" {
		return mode
	}
	return domain.ApprovalManual
}

// Policy is the approval port of the configuration: plugins answers for the
// plugins' tools, whose profiles EngineRegistrations gave their mode.
func (a ApprovalConfig) Policy(plugins application.ToolApprovalPolicyPort) application.ToolApprovalPolicyPort {
	return approvalPolicy{plugins: plugins, local: maps.Clone(a.LocalTools)}
}

type approvalPolicy struct {
	plugins application.ToolApprovalPolicyPort
	local   map[string]domain.ApprovalMode
}

func (p approvalPolicy) AutoApproves(id domain.ToolIdentity) bool {
	switch id.Kind {
	case domain.ToolKindLocal:
		return p.local["local_"+id.LocalOperation] == domain.ApprovalAuto
	case domain.ToolKindPlugin:
		return p.plugins != nil && p.plugins.AutoApproves(id)
	}
	return false
}
