package contract

import (
	"bytes"
	"encoding/json"
	"errors"

	"github.com/underpass-ai/AXLR/tui/domain"
	"github.com/underpass-ai/AXLR/tui/dto"
)

// MaxExecutionPolicyBytes bounds the policy object a surface reads.
const MaxExecutionPolicyBytes = 64 << 10

// ParseExecutionPolicy reads the contract's policy object, strictly: an
// unknown field or a malformed rule refuses the whole policy, as the
// service refuses unknown fields. The object may come wrapped as
// {"policy": {...}}, the way CreateSession carries it.
func ParseExecutionPolicy(raw []byte) (domain.ExecutionPolicy, error) {
	if len(raw) > MaxExecutionPolicyBytes {
		return domain.ExecutionPolicy{}, errors.New("the policy exceeds 64 KiB")
	}
	var wrapped struct {
		Policy json.RawMessage `json:"policy"`
	}
	if decodeExact(raw, &wrapped) == nil && wrapped.Policy != nil {
		raw = wrapped.Policy
	}
	var wire dto.ExecutionPolicy
	err := decodeExact(raw, &wire)
	if errors.Is(err, errTrailing) {
		return domain.ExecutionPolicy{}, errors.New("trailing data after the policy")
	}
	if err != nil {
		return domain.ExecutionPolicy{}, contractError("the policy must be the contract's object: level, tools.allow/tools.deny, memory.team and local_exec.require_prefix, with no other field", err)
	}
	return DomainExecutionPolicy(wire)
}

func strictDecoder(raw []byte) *json.Decoder {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder
}

// DomainExecutionPolicy validates a wire policy into the domain's.
func DomainExecutionPolicy(wire dto.ExecutionPolicy) (domain.ExecutionPolicy, error) {
	level, err := domain.ParsePolicyLevel(wire.Level)
	if err != nil {
		return domain.ExecutionPolicy{}, err
	}
	rules := func(in []dto.ExecutionPolicyRule) ([]domain.PolicyRule, error) {
		out := make([]domain.PolicyRule, 0, len(in))
		for _, rule := range in {
			parsed, err := domain.NewPolicyRule(rule.Name, rule.Arguments)
			if err != nil {
				return nil, err
			}
			out = append(out, parsed)
		}
		return out, nil
	}
	allow, err := rules(wire.Tools.Allow)
	if err != nil {
		return domain.ExecutionPolicy{}, err
	}
	deny, err := rules(wire.Tools.Deny)
	if err != nil {
		return domain.ExecutionPolicy{}, err
	}
	policy, err := domain.NewExecutionPolicy(level, allow, deny)
	if err != nil {
		return domain.ExecutionPolicy{}, err
	}
	if wire.LocalExec != nil {
		prefixes := make([]domain.PrefixRule, 0, len(wire.LocalExec.RequirePrefix))
		for _, rule := range wire.LocalExec.RequirePrefix {
			parsed, err := domain.NewPrefixRule(rule.Program, rule.Prefix)
			if err != nil {
				return domain.ExecutionPolicy{}, err
			}
			prefixes = append(prefixes, parsed)
		}
		// An empty local_exec is refused, not read as no rule: a policy
		// that meant to bind the commands' form must not run unbound.
		if policy, err = policy.WithRequiredPrefixes(prefixes); err != nil {
			return domain.ExecutionPolicy{}, err
		}
	}
	if wire.Memory == nil {
		return policy, nil
	}
	team, err := domain.NewMemoryTeam(wire.Memory.Team)
	if err != nil {
		return domain.ExecutionPolicy{}, err
	}
	return policy.WithMemoryTeam(team)
}

// ExecutionPolicy is the wire form of a policy, as GetSession shows it.
func ExecutionPolicy(policy domain.ExecutionPolicy) dto.ExecutionPolicy {
	rules := func(in []domain.PolicyRule) []dto.ExecutionPolicyRule {
		if len(in) == 0 {
			return nil
		}
		out := make([]dto.ExecutionPolicyRule, 0, len(in))
		for _, rule := range in {
			out = append(out, dto.ExecutionPolicyRule{Name: rule.Name, Arguments: rule.Arguments})
		}
		return out
	}
	wire := dto.ExecutionPolicy{Level: string(policy.Level()), Tools: dto.ExecutionPolicyTools{Allow: rules(policy.Allow()), Deny: rules(policy.Deny())}}
	if team, shared := policy.MemoryTeam(); shared {
		wire.Memory = &dto.ExecutionPolicyMemory{Team: string(team)}
	}
	if prefixes := policy.RequiredPrefixes(); len(prefixes) > 0 {
		// Written whenever the policy has it: the session's file, GetSession
		// and the receipt's digest all come from here, and a resumed or
		// successor session must keep the rule.
		wire.LocalExec = &dto.ExecutionPolicyLocalExec{}
		for _, rule := range prefixes {
			wire.LocalExec.RequirePrefix = append(wire.LocalExec.RequirePrefix, dto.ExecutionPolicyPrefixRule{Program: rule.Program, Prefix: rule.Prefix})
		}
	}
	return wire
}
