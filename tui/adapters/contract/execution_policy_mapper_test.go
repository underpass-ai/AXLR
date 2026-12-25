package contract

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/underpass-ai/AXLR/tui/domain"
)

const contractPolicy = `{"policy": {"level": "observe", "tools": {"allow": [{"name": "observability.query_logs"}, {"name": "local_read", "arguments": {"path": "logs/**"}}], "deny": [{"name": "local_exec"}]}}}`

// The contract's example parses, wrapped or bare, and comes back as it
// went; anything the contract does not name is refused.
func TestParseExecutionPolicyReadsTheContract(t *testing.T) {
	for name, raw := range map[string]string{"wrapped": contractPolicy, "bare": strings.TrimSuffix(strings.TrimPrefix(contractPolicy, `{"policy": `), "}")} {
		t.Run(name, func(t *testing.T) {
			policy, err := ParseExecutionPolicy([]byte(raw))
			if err != nil {
				t.Fatal(err)
			}
			if policy.Level() != domain.PolicyObserve || len(policy.Allow()) != 2 || policy.Allow()[1].Arguments["path"] != "logs/**" || len(policy.Deny()) != 1 || policy.Deny()[0].Name != "local_exec" {
				t.Fatalf("%+v", policy)
			}
			wire, _ := json.Marshal(ExecutionPolicy(policy))
			if string(wire) != `{"level":"observe","tools":{"allow":[{"name":"observability.query_logs"},{"name":"local_read","arguments":{"path":"logs/**"}}],"deny":[{"name":"local_exec"}]}}` {
				t.Fatalf("%s", wire)
			}
		})
	}
	// The team an execution shares its memory with rides the policy.
	team, err := ParseExecutionPolicy([]byte(`{"policy": {"level": "observe", "tools": {}, "memory": {"team": "qa"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if name, shared := team.MemoryTeam(); !shared || name != "qa" {
		t.Fatalf("%+v", team)
	}
	if wire, _ := json.Marshal(ExecutionPolicy(team)); string(wire) != `{"level":"observe","tools":{},"memory":{"team":"qa"}}` {
		t.Fatalf("%s", wire)
	}
	for name, raw := range map[string]string{
		"empty team":         `{"level":"observe","tools":{},"memory":{"team":""}}`,
		"team with a dot":    `{"level":"observe","tools":{},"memory":{"team":"qa.dev"}}`,
		"unknown memory key": `{"level":"observe","tools":{},"memory":{"team":"qa","store":"/x"}}`,
		"unknown field":      `{"level":"observe","tools":{},"budget":{}}`,
		"unknown rule field": `{"level":"observe","tools":{"allow":[{"name":"local_read","args":{}}]}}`,
		"unknown level":      `{"level":"autonomous","tools":{}}`,
		"bad rule":           `{"level":"observe","tools":{"deny":[{"name":""}]}}`,
		"not an object":      `[]`,
		"trailing data":      `{"level":"observe","tools":{}} {}`,
		"too large":          `{"level":"observe","tools":{"allow":[{"name":"` + strings.Repeat("a", MaxExecutionPolicyBytes) + `"}]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseExecutionPolicy([]byte(raw)); err == nil {
				t.Fatal("accepted")
			}
		})
	}
}

// local_exec.require_prefix parses, comes back as it went into the wire
// form GetSession, the session file and the receipt's digest read, and is
// refused when a rule is empty, misspelled or given twice.
func TestParseExecutionPolicyReadsRequirePrefix(t *testing.T) {
	const raw = `{"policy": {"level": "act-within-policy", "tools": {}, "local_exec": {"require_prefix": [{"program": "cargo", "prefix": ["flock", "/tmp/build.lock"]}]}}}`
	policy, err := ParseExecutionPolicy([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	rules := policy.RequiredPrefixes()
	if len(rules) != 1 || rules[0].Program != "cargo" || strings.Join(rules[0].Prefix, " ") != "flock /tmp/build.lock" {
		t.Fatalf("rules = %+v", rules)
	}
	wire, _ := json.Marshal(ExecutionPolicy(policy))
	if string(wire) != `{"level":"act-within-policy","tools":{},"local_exec":{"require_prefix":[{"program":"cargo","prefix":["flock","/tmp/build.lock"]}]}}` {
		t.Fatalf("%s", wire)
	}
	again, err := ParseExecutionPolicy(wire)
	if err != nil || len(again.RequiredPrefixes()) != 1 {
		t.Fatalf("round trip: %+v, %v", again, err)
	}
	// Without the rule the wire form is as it was, so a policy's digest
	// does not change.
	if plain, _ := json.Marshal(ExecutionPolicy(domain.ExecutionPolicy{})); strings.Contains(string(plain), "local_exec") {
		t.Fatalf("%s", plain)
	}
	for name, bad := range map[string]string{
		"empty object":      `{"level":"observe","tools":{},"local_exec":{}}`,
		"empty list":        `{"level":"observe","tools":{},"local_exec":{"require_prefix":[]}}`,
		"null list":         `{"level":"observe","tools":{},"local_exec":{"require_prefix":null}}`,
		"null prefix":       `{"level":"observe","tools":{},"local_exec":{"require_prefix":[{"program":"cargo","prefix":null}]}}`,
		"empty program":     `{"level":"observe","tools":{},"local_exec":{"require_prefix":[{"program":"","prefix":["flock","/l"]}]}}`,
		"empty prefix":      `{"level":"observe","tools":{},"local_exec":{"require_prefix":[{"program":"cargo","prefix":[]}]}}`,
		"no prefix":         `{"level":"observe","tools":{},"local_exec":{"require_prefix":[{"program":"cargo"}]}}`,
		"empty word":        `{"level":"observe","tools":{},"local_exec":{"require_prefix":[{"program":"cargo","prefix":["flock",""]}]}}`,
		"a path program":    `{"level":"observe","tools":{},"local_exec":{"require_prefix":[{"program":"/usr/bin/cargo","prefix":["flock","/l"]}]}}`,
		"twice":             `{"level":"observe","tools":{},"local_exec":{"require_prefix":[{"program":"cargo","prefix":["flock","/l"]},{"program":"cargo","prefix":["nice"]}]}}`,
		"unknown rule key":  `{"level":"observe","tools":{},"local_exec":{"require_prefix":[{"program":"cargo","prefix":["flock","/l"],"args":[]}]}}`,
		"unknown exec key":  `{"level":"observe","tools":{},"local_exec":{"require_prefix":[{"program":"cargo","prefix":["flock","/l"]}],"deny":[]}}`,
		"capitalised field": `{"level":"observe","tools":{},"Local_exec":{"require_prefix":[{"program":"cargo","prefix":["flock","/l"]}]}}`,
		"a string prefix":   `{"level":"observe","tools":{},"local_exec":{"require_prefix":[{"program":"cargo","prefix":"flock /l"}]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseExecutionPolicy([]byte(bad)); err == nil {
				t.Fatal("accepted")
			}
		})
	}
}
