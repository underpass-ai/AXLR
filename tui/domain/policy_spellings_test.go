package domain

import (
	"encoding/json"
	"path"
	"strings"
	"testing"

	axlr "github.com/underpass-ai/AXLR/domain"
)

func denyRule(name string, arguments map[string]string) []PolicyRule {
	return []PolicyRule{{Name: name, Arguments: arguments}}
}

// Issue #263: a deny rule's pattern forbids every spelling the tools
// resolve to the same file or program, not the text alone.
func TestPolicyDenyReadsEverySpelling(t *testing.T) {
	read := policyTool(t, "local_read", ToolKindLocal, "read")
	write := policyTool(t, "local_write", ToolKindLocal, "write")
	search := policyTool(t, "local_search", ToolKindLocal, "search")
	command := policyTool(t, "local_exec", ToolKindLocal, "exec")
	deliver := policyTool(t, "axlr_deliver", ToolKindHost, HostOperationDeliver)
	query := policyTool(t, "mcp_0a1b", ToolKindPlugin, "files/read")
	docs := denyRule("local_read", map[string]string{"path": "docs/**"})
	notes := denyRule("local_read", map[string]string{"path": "docs/notes.md"})
	src := denyRule("local_write", map[string]string{"path": "src/**"})
	git := denyRule("local_exec", map[string]string{"program": "git"})
	for name, tc := range map[string]struct {
		deny    []PolicyRule
		tool    AvailableTool
		args    string
		verdict PolicyVerdict
	}{
		"write ./src":                   {src, write, `{"path":"./src/bypass.py","content":"x=1"}`, PolicyForbid},
		"write src":                     {src, write, `{"path":"src/direct.py","content":"y=2"}`, PolicyForbid},
		"write src//":                   {src, write, `{"path":"src//x.py","content":"y"}`, PolicyForbid},
		"write src2 is not src":         {src, write, `{"path":"src2/x.py","content":"y"}`, PolicyAllow},
		"read ./docs":                   {docs, read, `{"path":"./docs/notes.md"}`, PolicyForbid},
		"read docs/./":                  {docs, read, `{"path":"docs/./notes.md"}`, PolicyForbid},
		"exact path, ./ spelling":       {notes, read, `{"path":"./docs/notes.md"}`, PolicyForbid},
		"exact path, /./ spelling":      {notes, read, `{"path":"docs/./notes.md"}`, PolicyForbid},
		"exact path spares a sibling":   {notes, read, `{"path":"docs/other.md"}`, PolicyAllow},
		"pattern written with ./":       {denyRule("local_read", map[string]string{"path": "./docs/**"}), read, `{"path":"docs/notes.md"}`, PolicyForbid},
		"search scope ./docs":           {denyRule("local_search", map[string]string{"path": "docs"}), search, `{"pattern":"x","path":"./docs/"}`, PolicyForbid},
		"search the root by empty path": {denyRule("local_search", map[string]string{"path": "."}), search, `{"pattern":"x","path":""}`, PolicyForbid},
		"deliver ./out":                 {denyRule("axlr_deliver", map[string]string{"path": "out/**"}), deliver, `{"name":"r.md","media_type":"text/markdown","description":"d","path":"./out/r.md"}`, PolicyForbid},
		"program by its path":           {git, command, `{"program":"/usr/bin/git","args":["status"]}`, PolicyForbid},
		"program ./git":                 {git, command, `{"program":"./git","args":[]}`, PolicyForbid},
		"program git.exe":               {git, command, `{"program":"git.exe","args":["status"]}`, PolicyForbid},
		"program behind env":            {git, command, `{"program":"env","args":["GIT_DIR=x","git","status"]}`, PolicyForbid},
		"program behind sudo -u":        {git, command, `{"program":"sudo","args":["-u","bot","/usr/bin/git","log"]}`, PolicyForbid},
		"program behind nice env":       {git, command, `{"program":"nice","args":["-n","5","env","git","log"]}`, PolicyForbid},
		"deny the wrapper itself":       {denyRule("local_exec", map[string]string{"program": "env"}), command, `{"program":"sudo","args":["env","ls"]}`, PolicyForbid},
		"gitk is not git":               {git, command, `{"program":"/usr/bin/gitk","args":[]}`, PolicyAllow},
		"args of the wrapped program":   {denyRule("local_exec", map[string]string{"program": "git", "args": `["push"*`}), command, `{"program":"env","args":["git","push","origin"]}`, PolicyForbid},
		"args spare another verb":       {denyRule("local_exec", map[string]string{"program": "git", "args": `["push"*`}), command, `{"program":"env","args":["git","status"]}`, PolicyAllow},
		"cwd ./secret":                  {denyRule("local_exec", map[string]string{"cwd": "secret/**"}), command, `{"program":"ls","args":[],"cwd":"./secret/a"}`, PolicyForbid},
		"absolute cwd in the workspace": {denyRule("local_exec", map[string]string{"cwd": "secret/**"}), command, `{"program":"ls","args":[],"cwd":"/home/bot/ws/secret/a"}`, PolicyForbid},
		"mcp arguments stay text":       {denyRule("files/read", map[string]string{"path": "docs/**"}), query, `{"path":"./docs/notes.md"}`, PolicyAllow},
	} {
		t.Run(name, func(t *testing.T) {
			policy := mustPolicy(t, PolicyActWithinPolicy, nil, tc.deny)
			verdict, reason := policy.Judge(tc.tool, policyArgs(t, tc.args))
			if verdict != tc.verdict || (verdict == PolicyForbid) != strings.Contains(reason, "is denied by the execution's policy") {
				t.Fatalf("verdict %d reason %q", verdict, reason)
			}
		})
	}
}

// An allow rule reads the value as it is: no spelling of a program or a
// path widens what it lets through.
func TestPolicyAllowReadsTheTextAlone(t *testing.T) {
	read := policyTool(t, "local_read", ToolKindLocal, "read")
	command := policyTool(t, "local_exec", ToolKindLocal, "exec")
	allowGit := []PolicyRule{{Name: "local_exec", Arguments: map[string]string{"program": "git"}}}
	allowDocs := []PolicyRule{{Name: "local_read", Arguments: map[string]string{"path": "docs/**"}}}
	for name, tc := range map[string]struct {
		allow   []PolicyRule
		tool    AvailableTool
		args    string
		verdict PolicyVerdict
	}{
		"git":                     {allowGit, command, `{"program":"git","args":[]}`, PolicyAllow},
		"another git by its path": {allowGit, command, `{"program":"/tmp/x/git","args":[]}`, PolicyForbid},
		"git behind env":          {allowGit, command, `{"program":"env","args":["git"]}`, PolicyForbid},
		"docs":                    {allowDocs, read, `{"path":"docs/notes.md"}`, PolicyAllow},
		"./docs as today":         {allowDocs, read, `{"path":"./docs/notes.md"}`, PolicyForbid},
	} {
		t.Run(name, func(t *testing.T) {
			policy := mustPolicy(t, PolicyActWithinPolicy, tc.allow, nil)
			if verdict, reason := policy.Judge(tc.tool, policyArgs(t, tc.args)); verdict != tc.verdict {
				t.Fatalf("verdict %d reason %q", verdict, reason)
			}
		})
	}
}

// rawDenies is the oracle: the deny match until 30 November 2026, each
// pattern over the argument's text as it is.
func rawDenies(rule PolicyRule, tool AvailableTool, arguments axlr.JSONValue) bool {
	return rule.matches(PolicyNames(tool), policyArguments(arguments))
}

var oraclePatterns = []string{"**/./**", "**/.", "**//**", "**/../**", "**/..", "../**", "**/.git/**", "src/**", "src/*", "src", "docs/notes.md", "docs/*.md", "**/notes.md", "**", "*", "?ocs/**", "./src/**", "docs/./notes.md", "src/**/x.py", "git", "g?t", "/usr/bin/*", "*git*", "[\"push\"*", "*push*"}

var oracleValues = []string{"src/x.py", "./src/x.py", "src/./x.py", "src//x.py", "src", "src/", "docs/notes.md", "./docs/notes.md", "docs/./notes.md", "docs//notes.md", "a/docs/notes.md", "", ".", "./", "/abs/src/x.py", "src/a/b/x.py", "git", "/usr/bin/git", "./git", "gitk", "env", "srcx/y"}

// The oracle: whatever the raw match forbade, the judge still forbids,
// for every tool kind and argument, so the normalisation loses no case
// the raw text caught.
func TestPolicyDenyKeepsEveryRawMatch(t *testing.T) {
	tools := []AvailableTool{
		policyTool(t, "local_read", ToolKindLocal, "read"),
		policyTool(t, "local_write", ToolKindLocal, "write"),
		policyTool(t, "local_search", ToolKindLocal, "search"),
		policyTool(t, "local_exec", ToolKindLocal, "exec"),
		policyTool(t, "axlr_deliver", ToolKindHost, HostOperationDeliver),
		policyTool(t, "mcp_0a1b", ToolKindPlugin, "files/read"),
	}
	for _, tool := range tools {
		for _, key := range []string{"path", "cwd", "program", "args"} {
			for _, pattern := range oraclePatterns {
				rule := PolicyRule{Name: "*", Arguments: map[string]string{key: pattern}}
				policy := mustPolicy(t, PolicyActWithinPolicy, nil, []PolicyRule{rule})
				for _, value := range oracleValues {
					fields := map[string]any{key: value}
					if key == "args" {
						fields = map[string]any{"program": "env", "args": []string{value, "push"}}
					}
					raw, _ := json.Marshal(fields)
					arguments := policyArgs(t, string(raw))
					if !rawDenies(rule, tool, arguments) {
						continue
					}
					if verdict, _ := policy.Judge(tool, arguments); verdict != PolicyForbid {
						t.Errorf("%s %s=%q: the raw match denied %q, the judge did not", tool.Definition.Name, key, pattern, value)
					}
				}
			}
		}
	}
}

// The second oracle: every spelling the file tools accept for one path
// (axlr.NewRelativePath, cleaned as the file adapter joins it) is
// forbidden wherever the clean path is, under every pattern. A spelling
// may be forbidden alone: a rule that refuses spellings ("**/./**") does
// just that.
func TestPolicyDenyJudgesASpellingAsItsFile(t *testing.T) {
	read := policyTool(t, "local_read", ToolKindLocal, "read")
	for _, file := range []string{"src/x.py", "docs/notes.md", "src/a/b/x.py", "notes.md", "srcx/y"} {
		spellings := []string{"./" + file, "././" + file, strings.ReplaceAll(file, "/", "/./"), strings.ReplaceAll(file, "/", "//"), "./" + strings.ReplaceAll(file, "/", "/./")}
		for _, pattern := range oraclePatterns {
			policy := mustPolicy(t, PolicyActWithinPolicy, nil, denyRule("local_read", map[string]string{"path": pattern}))
			want, _ := policy.Judge(read, policyArgs(t, `{"path":"`+file+`"}`))
			for _, spelling := range spellings {
				if _, err := axlr.NewRelativePath(spelling); err != nil || path.Clean(spelling) != file {
					continue // not a spelling of file the tools take
				}
				if got, _ := policy.Judge(read, policyArgs(t, `{"path":"`+spelling+`"}`)); want == PolicyForbid && got != PolicyForbid {
					t.Errorf("pattern %q: %q judged %d, its file %q %d", pattern, spelling, got, file, want)
				}
			}
		}
	}
}

// FuzzPolicyDenyKeepsRawMatches runs the oracle over any pattern and value.
func FuzzPolicyDenyKeepsRawMatches(f *testing.F) {
	for _, pattern := range oraclePatterns {
		for _, value := range oracleValues[:6] {
			f.Add(pattern, value)
		}
	}
	tools := []AvailableTool{
		{Definition: axlr.ToolDefinition{Name: "local_read"}, Identity: ToolIdentity{Kind: ToolKindLocal, LocalOperation: "read"}},
		{Definition: axlr.ToolDefinition{Name: "local_exec"}, Identity: ToolIdentity{Kind: ToolKindLocal, LocalOperation: "exec"}},
	}
	f.Fuzz(func(t *testing.T, pattern, value string) {
		rule := PolicyRule{Name: "*", Arguments: map[string]string{"path": pattern, "program": pattern}}
		if rule.Validate() != nil {
			return
		}
		policy, err := NewExecutionPolicy(PolicyActWithinPolicy, nil, []PolicyRule{rule})
		if err != nil {
			return
		}
		raw, _ := json.Marshal(map[string]string{"path": value, "program": value})
		arguments, err := axlr.NewJSONObject(raw)
		if err != nil {
			return
		}
		for _, tool := range tools {
			if rawDenies(rule, tool, arguments) {
				if verdict, _ := policy.Judge(tool, arguments); verdict != PolicyForbid {
					t.Fatalf("%s: the raw match denied %q under %q, the judge did not", tool.Definition.Name, value, pattern)
				}
			}
		}
	})
}

// The third oracle: a value already clean, as the tools would resolve it,
// gets exactly the raw match's verdict: a rule that refuses a spelling
// ("**/./**", "**/.", "**//**", as the dev team's policy has) never
// forbids a clean path (on 30 November 2026 the cleaned pattern "**/**"
// forbade every write of the dev team).
func TestPolicyDenyLeavesACleanPathAsTheRawMatchJudgedIt(t *testing.T) {
	write := policyTool(t, "local_write", ToolKindLocal, "write")
	for _, pattern := range oraclePatterns {
		rule := PolicyRule{Name: "local_write", Arguments: map[string]string{"path": pattern}}
		policy := mustPolicy(t, PolicyActWithinPolicy, nil, []PolicyRule{rule})
		for _, value := range append(oracleValues, "wt/axlr-bots/cmd/run.go", "wt/canary.txt", "docs/notes.md") {
			if value == "" || path.Clean(value) != value || strings.HasPrefix(value, "/") || strings.HasPrefix(pattern, "./") {
				continue // not a clean workspace path the file tools take
			}
			arguments := policyArgs(t, `{"path":"`+value+`","content":"x"}`)
			old := rawDenies(rule, write, arguments)
			verdict, _ := policy.Judge(write, arguments)
			if (verdict == PolicyForbid) != old {
				t.Errorf("pattern %q, clean %q: raw denied %v, judge %d", pattern, value, old, verdict)
			}
		}
	}
}
