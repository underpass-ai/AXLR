package domain

import (
	"path"
	"path/filepath"
	"strings"

	axlr "github.com/underpass-ai/AXLR/domain"
)

// ExecutionPolicy is what one execution may do with tools, decided by the
// program that runs it (docs/runtime-contract.md, "Policy per execution"):
// an autonomy level, the tools it may use and the ones it may not. With
// an allow list, every tool it does not name is forbidden; a deny rule
// wins over an allow rule. The policy only narrows: a call it allows
// still passes the run's approval level, the settings' rules, the work
// mode and the destructive list.
type ExecutionPolicy struct {
	level PolicyLevel
	allow []PolicyRule
	deny  []PolicyRule
	// memoryTeam is the team the execution shares its memory with; empty
	// when its memory is its own alone.
	memoryTeam MemoryTeam
	// prefixes are local_exec.require_prefix: programs a command may run
	// only behind a wrapper.
	prefixes []PrefixRule
}

func NewExecutionPolicy(level PolicyLevel, allow, deny []PolicyRule) (ExecutionPolicy, error) {
	policy := ExecutionPolicy{level: level}
	for _, rule := range allow {
		policy.allow = append(policy.allow, rule.clone())
	}
	for _, rule := range deny {
		policy.deny = append(policy.deny, rule.clone())
	}
	return policy, policy.Validate()
}

func (p ExecutionPolicy) Validate() error {
	if err := p.level.Validate(); err != nil {
		return err
	}
	for _, rule := range append(append([]PolicyRule(nil), p.allow...), p.deny...) {
		if err := rule.Validate(); err != nil {
			return err
		}
	}
	if p.prefixes != nil {
		if err := validPrefixRules(p.prefixes); err != nil {
			return err
		}
	}
	if p.memoryTeam != "" {
		return p.memoryTeam.Validate()
	}
	return nil
}

// WithRequiredPrefixes is the policy with local_exec.require_prefix: each
// rule's program runs only right behind its prefix, at the top of a
// command or in a shell string it runs (policy_prefix_judge.go).
func (p ExecutionPolicy) WithRequiredPrefixes(rules []PrefixRule) (ExecutionPolicy, error) {
	if err := validPrefixRules(rules); err != nil {
		return ExecutionPolicy{}, err
	}
	required := p.clone()
	required.prefixes = clonePrefixRules(rules)
	return required, nil
}

// RequiredPrefixes are the policy's require_prefix rules, copied; nil
// when it has none.
func (p ExecutionPolicy) RequiredPrefixes() []PrefixRule { return clonePrefixRules(p.prefixes) }

// WithMemoryTeam is the policy with the execution's memory shared with a
// team: the store the program gave is the team's, the execution reads all
// of it and writes its own about and the team's.
func (p ExecutionPolicy) WithMemoryTeam(team MemoryTeam) (ExecutionPolicy, error) {
	if err := team.Validate(); err != nil {
		return ExecutionPolicy{}, err
	}
	shared := p.clone()
	shared.memoryTeam = team
	return shared, nil
}

// MemoryTeam is the team the execution shares its memory with, if any.
func (p ExecutionPolicy) MemoryTeam() (MemoryTeam, bool) {
	return p.memoryTeam, p.memoryTeam != ""
}

func (p ExecutionPolicy) Level() PolicyLevel { return p.level }

// Allow and Deny are the rules as given, copied.
func (p ExecutionPolicy) Allow() []PolicyRule { return cloneRules(p.allow) }
func (p ExecutionPolicy) Deny() []PolicyRule  { return cloneRules(p.deny) }

func (p ExecutionPolicy) clone() ExecutionPolicy {
	return ExecutionPolicy{level: p.level, allow: cloneRules(p.allow), deny: cloneRules(p.deny), memoryTeam: p.memoryTeam, prefixes: clonePrefixRules(p.prefixes)}
}

func cloneRules(rules []PolicyRule) []PolicyRule {
	if rules == nil {
		return nil
	}
	out := make([]PolicyRule, 0, len(rules))
	for _, rule := range rules {
		out = append(out, rule.clone())
	}
	return out
}

// Judge is the policy's verdict on one resolved call, with the reason
// the model reads when the call is forbidden. The bridge axlr_call_tool
// never arrives here: the call resolves to the MCP tool it names.
func (p ExecutionPolicy) Judge(tool AvailableTool, arguments axlr.JSONValue) (PolicyVerdict, string) {
	names, values := PolicyNames(tool), policyArguments(arguments)
	label := string(tool.Definition.Name)
	spellings := policySpellings(tool, arguments)
	for _, rule := range p.deny {
		if rule.denies(names, spellings) {
			return PolicyForbid, label + " is denied by the execution's policy (rule " + rule.Name + ")"
		}
	}
	if len(p.prefixes) > 0 && isLocal(tool, "exec") {
		// Before every level and allow rule: a command in the wrong form
		// is refused under each of them, act-with-approval included, so
		// no card offers to run it.
		if reason := judgePrefixes(p.prefixes, arguments); reason != "" {
			return PolicyForbid, label + ": " + reason
		}
	}
	if isHost(tool, HostOperationTools) {
		// The listing is filtered by this policy; the model may always
		// read what it is left.
		return PolicyAllow, ""
	}
	listed := false
	if len(p.allow) > 0 {
		named := false
		for _, rule := range p.allow {
			if rule.matches(names, values) {
				listed = true
				break
			}
			named = named || rule.matchesName(names)
		}
		if !listed {
			if named {
				return PolicyForbid, "the arguments of " + label + " match no allow rule of the execution's policy"
			}
			return PolicyForbid, label + " is not in the execution's allow list (" + policyRuleNames(p.allow) + ")"
		}
	}
	if isHost(tool, HostOperationDeliver) {
		return p.judgeDelivery(label, arguments)
	}
	if ReadsOnly(tool.Identity) || isHost(tool, HostOperationRemember) {
		// axlr_remember writes the execution's own memory, not the system
		// it observes: an observing bot that may not change a file or run
		// a command still keeps what it learned for its next task (8
		// November 2026: no observe bot had recorded anything). Where the
		// policy binds memory, the about is the bot's own.
		return PolicyAllow, ""
	}
	plugin := tool.Identity.Kind == ToolKindPlugin
	switch p.level {
	case PolicyObserve:
		if plugin && listed {
			return PolicyAllow, ""
		}
		return PolicyForbid, "the execution's policy observes: " + label + " is not a read"
	case PolicyPropose:
		if plugin && listed || isLocal(tool, "write", "edit") && proposalPath(arguments) {
			return PolicyAllow, ""
		}
		return PolicyForbid, "the execution's policy proposes: " + label + " may only write a plan or a diff (.md, .mdx, .txt, .rst, a file under docs/, .diff or .patch)"
	case PolicyActWithApproval:
		return PolicyAsk, ""
	}
	return PolicyAllow, ""
}

// judgeDelivery judges axlr_deliver as what it does: a file delivered by
// path is a read, allowed at every level; inline content writes the
// deliverables file, judged as a local_write of its name.
func (p ExecutionPolicy) judgeDelivery(label string, arguments axlr.JSONValue) (PolicyVerdict, string) {
	if !DeliversInline(arguments) {
		return PolicyAllow, ""
	}
	switch p.level {
	case PolicyObserve:
		return PolicyForbid, "the execution's policy observes: " + label + " may deliver a workspace file by path, not write content"
	case PolicyPropose:
		if proposalTarget(deliveredName(arguments)) {
			return PolicyAllow, ""
		}
		return PolicyForbid, "the execution's policy proposes: " + label + " may write only a plan or a diff inline (a .md, .mdx, .txt, .rst, .diff or .patch name); deliver other files by path"
	case PolicyActWithApproval:
		return PolicyAsk, ""
	}
	return PolicyAllow, ""
}

// AsksForEachWrite reports the level that puts every allowed write under a
// decision.
func (p ExecutionPolicy) AsksForEachWrite() bool { return p.level == PolicyActWithApproval }

// OfferedTools is the snapshot without the tools the policy forbids by
// name, so the model is not offered what it may not call: a tool a deny
// rule names as a whole, one an allow list leaves out, a write under
// observe, a command or an MCP tool the allow list does not vouch for
// under propose. axlr_tools stays, and axlr_call_tool while an MCP tool
// is offered, and axlr_correct_call while a write or a command is.
func (p ExecutionPolicy) OfferedTools(snapshot []AvailableTool) []AvailableTool {
	plugins, acts := false, false
	for _, tool := range snapshot {
		if !p.offers(tool) {
			continue
		}
		plugins = plugins || tool.Identity.Kind == ToolKindPlugin
		acts = acts || isLocal(tool, "write", "edit", "exec")
	}
	out := make([]AvailableTool, 0, len(snapshot))
	for _, tool := range snapshot {
		switch {
		case isHost(tool, HostOperationTools), isHost(tool, HostOperationCallTool):
			if p.deniedByName(tool) || (isHost(tool, HostOperationCallTool) && !plugins) {
				continue
			}
		case isHost(tool, HostOperationCorrectCall):
			// It stands for the call it corrects, which is judged itself.
			if p.deniedByName(tool) || !acts {
				continue
			}
		case !p.offers(tool):
			continue
		}
		out = append(out, tool)
	}
	return out
}

func (p ExecutionPolicy) deniedByName(tool AvailableTool) bool {
	names := PolicyNames(tool)
	for _, rule := range p.deny {
		if rule.byName() && rule.matchesName(names) {
			return true
		}
	}
	return false
}

// offers reports a tool the policy may allow with the right arguments.
func (p ExecutionPolicy) offers(tool AvailableTool) bool {
	if p.deniedByName(tool) {
		return false
	}
	names := PolicyNames(tool)
	listed := false
	if len(p.allow) > 0 {
		for _, rule := range p.allow {
			if rule.matchesName(names) {
				listed = true
				break
			}
		}
		if !listed {
			return false
		}
	}
	if ReadsOnly(tool.Identity) || isHost(tool, HostOperationDeliver) || isHost(tool, HostOperationRemember) {
		// axlr_deliver delivers a file by path at every level;
		// axlr_remember writes the execution's own memory.
		return true
	}
	plugin := tool.Identity.Kind == ToolKindPlugin
	switch p.level {
	case PolicyObserve:
		return plugin && listed
	case PolicyPropose:
		return plugin && listed || isLocal(tool, "write", "edit")
	}
	return true
}

func isHost(tool AvailableTool, operation string) bool {
	return tool.Identity.Kind == ToolKindHost && tool.Identity.LocalOperation == operation
}

func isLocal(tool AvailableTool, operations ...string) bool {
	if tool.Identity.Kind != ToolKindLocal {
		return false
	}
	for _, operation := range operations {
		if tool.Identity.LocalOperation == operation {
			return true
		}
	}
	return false
}

// proposalPath reports a write a proposing execution may make: a document
// (as the writer modes allow) or a .diff or .patch file in the workspace.
func proposalPath(arguments axlr.JSONValue) bool {
	return proposalTarget(policyArguments(arguments)["path"])
}

// proposalTarget reports a workspace path a proposing execution may write.
func proposalTarget(target string) bool {
	if documentPath(target) {
		return true
	}
	relative, err := axlr.NewRelativePath(target)
	if err != nil {
		return false
	}
	clean := path.Clean(filepath.ToSlash(string(relative)))
	if strings.HasPrefix(clean, "../") || clean == ".." {
		return false
	}
	ext := strings.ToLower(path.Ext(clean))
	return ext == ".diff" || ext == ".patch"
}
