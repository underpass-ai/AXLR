package domain

import (
	"bytes"
	"encoding/json"
	"path"
	"path/filepath"
	"strings"

	axlr "github.com/underpass-ai/AXLR/domain"
)

// policySpellings lists, for each argument of a call, every text a deny
// rule's pattern is matched against: the value as the call carries it
// and, for an argument whose meaning the console knows, the other
// spellings that name the same file, directory or program. A deny rule
// written for one spelling forbids them all; an allow rule reads the
// value as it is, so it never allows more than its text says.
//
// Until 30 November 2026 a deny rule matched the text alone, and
// "./src/x.py", "docs/./notes.md" and "/usr/bin/git" ran where "src/**",
// "docs/**" and "git" were denied (issue #263).
func policySpellings(tool AvailableTool, arguments axlr.JSONValue) map[string]policySpelling {
	values := policyArguments(arguments)
	out := make(map[string]policySpelling, len(values))
	for key, value := range values {
		out[key] = policySpelling{texts: []string{value}}
	}
	for _, key := range pathArguments(tool) {
		if value, present := values[key]; present {
			out[key] = policySpelling{texts: pathSpellings(value), path: true}
		}
	}
	if isLocal(tool, "exec") {
		if program, present := values["program"]; present {
			programs, argvs := programSpellings(program, execArgs(arguments))
			out["program"] = policySpelling{texts: programs}
			if args, has := out["args"]; has {
				out["args"] = policySpelling{texts: appendNew(args.texts, argvs...)}
			}
		}
	}
	return out
}

// policySpelling is one argument's spellings; path marks a workspace
// path, whose deny pattern is read clean too.
type policySpelling struct {
	texts []string
	path  bool
}

// pathArguments names the arguments a tool resolves as a workspace path:
// the file of a read, write or edit, the scope of a search or a listing,
// the directory of a command and the file axlr_deliver hands over. An MCP
// tool's arguments are its server's to read, so they stay text.
func pathArguments(tool AvailableTool) []string {
	switch {
	case isLocal(tool, "read", "write", "edit", "search", "list"), isHost(tool, HostOperationDeliver):
		return []string{"path"}
	case isLocal(tool, "exec"):
		return []string{"cwd"}
	}
	return nil
}

// pathSpellings is a path as given and as the tools resolve it: slash
// separated and clean, so "./src/x", "src/./x" and "src//x" read as
// "src/x", and an empty scope or cwd as ".". An absolute path, which a
// command's cwd may be when it lies in the workspace, adds each of its
// tails ("ws/src", "src"), since the judge does not know where the
// workspace begins: a rule on "src/**" forbids "/home/bot/ws/src/x".
func pathSpellings(value string) []string {
	slashed := filepath.ToSlash(value)
	clean := path.Clean(slashed)
	out := appendNew([]string{value}, slashed, clean)
	if filepath.IsAbs(value) || strings.HasPrefix(clean, "/") {
		for i := 0; i < len(clean); i++ {
			if clean[i] == '/' && i+1 < len(clean) {
				out = appendNew(out, clean[i+1:])
			}
		}
	}
	return out
}

// programSpellings is a command's program as given, by its base name
// ("/usr/bin/git" is git, "git.exe" too) and, behind sudo, doas, env,
// nice, time or nohup, the program the wrapper runs, with the arguments
// that program receives. A shell's -c string is not read here: deny the
// shells too where that matters (the destructive list reads the string).
func programSpellings(program string, args []string) ([]string, []string) {
	programs := programNames(nil, program)
	var argvs []string
	for {
		next, rest, wrapped := unwrapOnce(program, args)
		if !wrapped {
			break
		}
		program, args = next, rest
		programs = programNames(programs, program)
		argvs = appendNew(argvs, compactJSON(args))
	}
	return programs, argvs
}

func programNames(out []string, program string) []string {
	out = appendNew(out, program)
	for _, base := range []string{filepath.Base(program), path.Base(filepath.ToSlash(program))} {
		out = appendNew(out, base)
		if ext := filepath.Ext(base); strings.EqualFold(ext, ".exe") {
			out = appendNew(out, strings.TrimSuffix(base, ext))
		}
	}
	return out
}

// execArgs is a command's argument list, nil when it is not a list of
// strings.
func execArgs(arguments axlr.JSONValue) []string {
	var fields struct {
		Args []string `json:"args"`
	}
	if json.Unmarshal(arguments.Bytes(), &fields) != nil {
		return nil
	}
	return fields.Args
}

// compactJSON writes args as policyArguments reads a list: compact JSON,
// with < > & as they are.
func compactJSON(args []string) string {
	if args == nil {
		args = []string{}
	}
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if encoder.Encode(args) != nil {
		return ""
	}
	return strings.TrimSuffix(buffer.String(), "\n")
}

func appendNew(out []string, values ...string) []string {
	for _, value := range values {
		known := false
		for _, have := range out {
			if have == value {
				known = true
				break
			}
		}
		if !known {
			out = append(out, value)
		}
	}
	return out
}

// deniedBy reports a deny pattern that matches one of the spellings. Over
// a path, a pattern is also read without its leading "./" ("./src/**"
// forbids "src/x"), and never cleaned further: a rule that refuses a
// spelling, such as "**/./**", "**/." or "**//**", must keep matching that
// spelling and nothing else. The pattern was once cleaned whole, and
// "**/./**" read as "**/**" forbade every write of the dev team (30
// November 2026, between #274 and its fix).
func (a policySpelling) deniedBy(pattern string) bool {
	patterns := []string{pattern}
	if a.path {
		trimmed := filepath.ToSlash(pattern)
		for strings.HasPrefix(trimmed, "./") {
			trimmed = trimmed[2:]
		}
		if trimmed != "" {
			patterns = appendNew(patterns, trimmed)
		}
	}
	for _, spelling := range a.texts {
		for _, candidate := range patterns {
			if globMatch(candidate, spelling) {
				return true
			}
		}
	}
	return false
}
