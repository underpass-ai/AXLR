package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// Forged tools are the model's own workspace tools: it writes a small program
// with axlr_forge_tool, calls it at once with axlr_run_tool and drops it with
// axlr_remove_tool, in the same session and without restarting the console.
// The host tools are fixed, so a forged tool changes neither the request's
// tools nor the system prompt; axlr_tools lists the forged tools beside the
// plugin ones.
const (
	HostForgeToolName  root.ToolName = "axlr_forge_tool"
	HostRunToolName    root.ToolName = "axlr_run_tool"
	HostRemoveToolName root.ToolName = "axlr_remove_tool"
	// ForgedToolsDir is where a workspace keeps its forged tools' files, one
	// directory per tool; the registry, which only axlr_forge_tool writes,
	// lives in the console's state.
	ForgedToolsDir = ".axlr/tools"
)

// Bounds of one forged tool.
const (
	maxForgedFiles          = 8
	maxForgedFileBytes      = 64 * 1024
	maxForgedBytes          = 256 * 1024
	maxForgedArgs           = 32
	maxForgedArgBytes       = 1024
	maxForgedDescription    = 1000
	maxForgedSchemaBytes    = 16 * 1024
	maxForgedArgumentsBytes = 64 * 1024
	// MaxCatalogFileBytes bounds one file of a catalog tool, as the registry
	// does: its data files are published and signed, not written by a model.
	MaxCatalogFileBytes = 256 * 1024
	maxCatalogBytes     = maxForgedFiles * MaxCatalogFileBytes
)

// forgedFileLimits bound a tool's files: one, and all of them.
type forgedFileLimits struct{ file, total int }

// maxForgedTimeoutMS is the longest a forged tool may ask to run: the
// runtime's hard limit (runtime.HardTimeout), which axlr_run_tool cannot
// exceed; the runtime still caps it at its own MaxTimeout.
const maxForgedTimeoutMS = int64(5 * 60 * 1000)

var (
	forgedToolName = regexp.MustCompile(`^[a-z][a-z0-9_]{1,47}$`)
	forgedProgram  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$`)
)

func forgeSchema() string {
	return `{"type":"object","properties":{` +
		`"name":{"type":"string","pattern":"^[a-z][a-z0-9_]{1,47}$"},` +
		`"description":{"type":"string","minLength":1,"maxLength":1000},` +
		`"input_schema":{"type":"object"},` +
		`"program":{"type":"string","minLength":1,"maxLength":64},` +
		`"args":{"type":"array","maxItems":32,"items":{"type":"string","maxLength":1024}},` +
		`"timeout_ms":{"type":"integer","minimum":1,"maximum":300000,"description":"How long axlr_run_tool lets this tool run, in milliseconds; at most 300000, absent keeps the 30 s default. For long-running tools such as benchmarks or builds."},` +
		`"files":{"type":"array","minItems":1,"maxItems":8,"items":{"type":"object","properties":{"path":{"type":"string","minLength":1,"maxLength":256},"content":{"type":"string"}},"required":["path","content"],"additionalProperties":false}}},` +
		`"required":["name","description","input_schema","program","args","files"],"additionalProperties":false}`
}

// ForgeTool is axlr_forge_tool.
func ForgeTool() domain.AvailableTool {
	identity, _ := domain.NewHostToolIdentity(domain.HostOperationForgeTool)
	schema, _ := root.NewJSONObject([]byte(forgeSchema()))
	schema = requiredWhy(schema)
	return domain.AvailableTool{Identity: identity, Definition: root.ToolDefinition{
		Name:        HostForgeToolName,
		Description: "Create or replace a tool of this workspace when no local, host, plugin or forged tool does the job (search axlr_tools first; it lists forged tools). Write it as small files under " + ForgedToolsDir + "/<name>/; the console runs program (a name on PATH, such as python3, bash or node) with args from the workspace root, passes the arguments as one JSON object on stdin and returns stdout, stderr and the exit code. args must name one of the tool's files by its workspace path, " + ForgedToolsDir + "/<name>/<file>. input_schema is the JSON Schema of the arguments; description says what it does and returns. timeout_ms (optional, at most 300000) is how long axlr_run_tool lets the tool run; absent keeps the 30 s default, so set it for a tool that legitimately runs longer (a benchmark, a build). Keep it focused, deterministic and free of secrets; print the result on stdout and fail with a nonzero exit and a message on stderr. To fix a tool, forge it again under the same name; to drop one, call axlr_remove_tool, not a file deletion. Approved like local_write; the tool is callable at once with axlr_run_tool.",
		Parameters:  schema,
	}}
}

// RunTool is axlr_run_tool.
func RunTool() domain.AvailableTool {
	identity, _ := domain.NewHostToolIdentity(domain.HostOperationRunTool)
	schema, _ := root.NewJSONObject([]byte(`{"type":"object","properties":{"name":{"type":"string","minLength":1},"arguments":{"type":"object"},"why":{"type":"string","minLength":1,"maxLength":240,"description":"` + whyDescription + `"}},"required":["name","arguments","why"],"additionalProperties":false}`))
	return domain.AvailableTool{Identity: identity, Definition: root.ToolDefinition{
		Name:        HostRunToolName,
		Description: "Run a tool forged with axlr_forge_tool in this workspace by its exact name, with arguments that match its input_schema (axlr_tools with name returns it) and a one-sentence why. The result is its exit code, stdout and stderr. The tool runs under the timeout it declared at forge time (timeout_ms, at most 300000 ms) or the 30 s default; a run still going then is stopped and fails with its output so far, and to give it longer, forge it again with a larger timeout_ms. A tool whose files changed since it was forged is refused until it is forged again. Approved like local_exec.",
		Parameters:  schema,
	}}
}

// RemoveTool is axlr_remove_tool.
func RemoveTool() domain.AvailableTool {
	identity, _ := domain.NewHostToolIdentity(domain.HostOperationRemoveTool)
	schema, _ := root.NewJSONObject([]byte(`{"type":"object","properties":{"name":{"type":"string","pattern":"^[a-z][a-z0-9_]{1,47}$"}},"required":["name"],"additionalProperties":false}`))
	schema = requiredWhy(schema)
	return domain.AvailableTool{Identity: identity, Definition: root.ToolDefinition{
		Name:        HostRemoveToolName,
		Description: "Uninstall a tool forged with axlr_forge_tool in this workspace by its exact name: deletes its directory under " + ForgedToolsDir + "/ and unregisters it, so axlr_tools no longer lists it. Deleting the files any other way leaves the tool registered and broken. Works on a tool whose files are already missing or changed. Approved like local_write.",
		Parameters:  schema,
	}}
}

// offersForge reports whether a request offers the forged-tool host tools:
// the console keeps forged tools and the session is an ordinary one, not a
// ceremony or a plan task, whose steps have their own tools.
func (u ContinueTurnUseCase) offersForge(s domain.Session) bool {
	if u.Forge == nil {
		return false
	}
	_, live := s.Ceremony()
	return !live && !s.Mode().StartsCeremony() && s.Mode() != domain.ModeTask
}

// forgeArgs are axlr_forge_tool's arguments.
type forgeArgs struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
	Program     string          `json:"program"`
	Args        []string        `json:"args"`
	TimeoutMS   int64           `json:"timeout_ms"`
	Files       []ForgedFile    `json:"files"`
	// Why is the call's reason (whyTools); the card shows it.
	Why string `json:"why"`
}

// parseForge decodes and validates axlr_forge_tool's arguments without
// touching the workspace, so the same checks run before the card.
func parseForge(arguments root.JSONValue) (forgeArgs, []ForgedFile, error) {
	var args forgeArgs
	decoder := json.NewDecoder(strings.NewReader(string(arguments.Bytes())))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&args); err != nil {
		return args, nil, schemaError("axlr_forge_tool arguments must match its schema: name, description, input_schema, program, args, files", err)
	}
	files, err := validateForgeTool(args.Name, args.Description, args.InputSchema, args.Program, args.Args, args.Files, args.TimeoutMS, forgedFileLimits{maxForgedFileBytes, maxForgedBytes})
	return args, files, err
}

// hostForge validates axlr_forge_tool's arguments and registers the tool.
func (u HostToolUseCase) hostForge(ctx context.Context, session domain.Session, arguments root.JSONValue) (any, error) {
	if u.Forge == nil {
		return nil, errors.New("forged tools are not enabled in this console")
	}
	args, files, err := parseForge(arguments)
	if err != nil {
		return nil, err
	}
	state := session.Export()
	tool := ForgedTool{Name: args.Name, Description: strings.TrimSpace(args.Description), InputSchema: args.InputSchema, Program: args.Program, Args: args.Args, Session: string(state.ID), TimeoutMS: args.TimeoutMS}
	stored, replaced, err := u.Forge.Forge(ctx, string(state.Workspace), tool, files)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(files))
	for _, file := range files {
		paths = append(paths, ForgedToolsDir+"/"+stored.Name+"/"+file.Path)
	}
	result := map[string]any{"forged": stored.Name, "replaced": replaced, "files": paths, "command": append([]string{stored.Program}, stored.Args...), "call_with": string(HostRunToolName)}
	if stored.TimeoutMS > 0 {
		result["timeout_ms"] = stored.TimeoutMS
	}
	return result, nil
}

// hostRemove unregisters a forged tool and deletes its files.
func (u HostToolUseCase) hostRemove(ctx context.Context, session domain.Session, arguments root.JSONValue) (any, error) {
	if u.Forge == nil {
		return nil, errors.New("forged tools are not enabled in this console")
	}
	var args struct {
		Name string `json:"name"`
		Why  string `json:"why"`
	}
	decoder := json.NewDecoder(strings.NewReader(string(arguments.Bytes())))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&args); err != nil {
		return nil, schemaError("axlr_remove_tool arguments must be name", err)
	} else if args.Name == "" {
		return nil, errors.New("axlr_remove_tool arguments must be name")
	}
	if !forgedToolName.MatchString(args.Name) {
		return nil, fmt.Errorf("unknown forged tool %q; axlr_tools lists the forged tools", args.Name)
	}
	found, err := u.Forge.Remove(ctx, string(session.Export().Workspace), args.Name)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("unknown forged tool %q; axlr_tools lists the forged tools", args.Name)
	}
	return map[string]any{"removed": args.Name, "deleted": ForgedToolsDir + "/" + args.Name}, nil
}

// validateForgeTool checks a tool before anything is written and returns its
// files with clean paths. timeoutMS is the tool's declared exec timeout: a
// negative value or one over the cap is refused here, before the card, and
// the run path calls it with the stored value too, so a registry edited by
// hand is refused the same way.
func validateForgeTool(name, description string, schema json.RawMessage, program string, args []string, files []ForgedFile, timeoutMS int64, limits forgedFileLimits) ([]ForgedFile, error) {
	if timeoutMS < 0 || timeoutMS > maxForgedTimeoutMS {
		return nil, fmt.Errorf("timeout_ms must be between 1 and %d, or absent for the default", maxForgedTimeoutMS)
	}
	if !forgedToolName.MatchString(name) {
		return nil, errors.New("name must be 2-48 lowercase letters, digits or underscores, starting with a letter")
	}
	if strings.TrimSpace(description) == "" || len(description) > maxForgedDescription {
		return nil, fmt.Errorf("description must be 1-%d bytes", maxForgedDescription)
	}
	if len(schema) > maxForgedSchemaBytes {
		return nil, fmt.Errorf("input_schema exceeds %d bytes", maxForgedSchemaBytes)
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(schema, &object) != nil || object == nil {
		return nil, errors.New("input_schema must be a JSON Schema object")
	}
	var kind string
	if raw, ok := object["type"]; !ok || json.Unmarshal(raw, &kind) != nil || kind != "object" {
		return nil, errors.New(`input_schema must have "type": "object"; the arguments are one JSON object`)
	}
	if !forgedProgram.MatchString(program) {
		return nil, errors.New("program must be a program name on PATH, such as python3, bash or node, not a path")
	}
	if len(args) > maxForgedArgs {
		return nil, fmt.Errorf("args exceeds %d items", maxForgedArgs)
	}
	if len(files) == 0 || len(files) > maxForgedFiles {
		return nil, fmt.Errorf("files must list 1-%d files", maxForgedFiles)
	}
	clean := make([]ForgedFile, 0, len(files))
	seen := map[string]bool{}
	total := 0
	own := ForgedToolsDir + "/" + name + "/"
	for _, file := range files {
		// Models name a file by its workspace path as often as by its path
		// in the tool's directory (seen with claude-haiku-5.5 on 9 Oct
		// 2026); both mean the same file.
		relative := path.Clean(strings.TrimPrefix(path.Clean(file.Path), own))
		if file.Path == "" || strings.Contains(file.Path, "\\") || path.IsAbs(file.Path) || relative == "." || relative == ".." || strings.HasPrefix(relative, "../") || strings.HasPrefix(relative, ForgedToolsDir+"/") {
			return nil, fmt.Errorf("file path %q must be inside the tool's directory: main.py or %smain.py", file.Path, own)
		}
		if seen[relative] {
			return nil, fmt.Errorf("file path %q is listed twice", file.Path)
		}
		seen[relative] = true
		if len(file.Content) > limits.file {
			return nil, fmt.Errorf("file %q exceeds %d bytes", file.Path, limits.file)
		}
		total += len(file.Content)
		clean = append(clean, ForgedFile{Path: relative, Content: file.Content})
	}
	if total > limits.total {
		return nil, fmt.Errorf("files exceed %d bytes in all", limits.total)
	}
	names := false
	for _, arg := range args {
		if len(arg) > maxForgedArgBytes {
			return nil, fmt.Errorf("an args item exceeds %d bytes", maxForgedArgBytes)
		}
		if relative, ok := strings.CutPrefix(path.Clean(arg), own); ok && seen[relative] {
			names = true
		}
	}
	if !names {
		return nil, fmt.Errorf("args must name one of the tool's files by its workspace path, such as %s%s", own, clean[0].Path)
	}
	return clean, nil
}

// hostRun runs a forged tool through local_exec: the runtime's confinement
// and sandbox apply as to any program; the tool runs under its declared
// timeout_ms when it forged one, and under the runtime's default otherwise.
func (u HostToolUseCase) hostRun(ctx context.Context, session domain.Session, arguments root.JSONValue) (domain.ToolOutcome, error) {
	if u.Forge == nil {
		return hostFailure(errors.New("forged tools are not enabled in this console")), nil
	}
	if u.Tools == nil {
		return hostFailure(errors.New("forged tools need the local runtime")), nil
	}
	tool, input, err := u.prepareRun(ctx, session, arguments)
	if err != nil {
		return hostFailure(err), nil
	}
	exec := map[string]any{"program": tool.Program, "args": tool.Args, "stdin": string(input.Bytes())}
	if tool.TimeoutMS > 0 {
		exec["timeout_ms"] = tool.TimeoutMS
	}
	command, err := json.Marshal(exec)
	if err != nil {
		return hostFailure(err), nil
	}
	value, err := root.NewJSONObject(command)
	if err != nil {
		return hostFailure(err), nil
	}
	return u.Tools.Execute(ctx, localIdentity("exec"), value)
}

// prepareRun finds the forged tool axlr_run_tool names, checks that its
// files are the ones forged and that the arguments match its schema; it
// runs nothing, so the same checks run before the card.
func (u HostToolUseCase) prepareRun(ctx context.Context, session domain.Session, arguments root.JSONValue) (ForgedTool, root.JSONValue, error) {
	var args struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
		// Why is the console's, shown on the card and kept with the turn.
		Why string `json:"why"`
	}
	decoder := json.NewDecoder(strings.NewReader(string(arguments.Bytes())))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&args); err != nil || args.Name == "" {
		return ForgedTool{}, root.JSONValue{}, errors.New("axlr_run_tool arguments must be name, arguments and why")
	}
	input, err := root.NewJSONObject(args.Arguments)
	if err != nil {
		return ForgedTool{}, root.JSONValue{}, errors.New("arguments must be a JSON object")
	}
	if len(input.Bytes()) > maxForgedArgumentsBytes {
		return ForgedTool{}, root.JSONValue{}, fmt.Errorf("arguments exceed %d bytes", maxForgedArgumentsBytes)
	}
	workspace := string(session.Export().Workspace)
	tools, err := u.Forge.List(ctx, workspace)
	if err != nil {
		return ForgedTool{}, root.JSONValue{}, err
	}
	tool, found := findForged(tools, args.Name)
	if !found {
		return ForgedTool{}, root.JSONValue{}, fmt.Errorf("unknown forged tool %q; search axlr_tools or forge it with axlr_forge_tool", args.Name)
	}
	// A registry edited by hand cannot ask for a timeout the forge would
	// have refused; the run is refused before its card the same way.
	if tool.TimeoutMS < 0 || tool.TimeoutMS > maxForgedTimeoutMS {
		return ForgedTool{}, root.JSONValue{}, fmt.Errorf("forged tool %q has timeout_ms %d outside 1-%d; forge it again", tool.Name, tool.TimeoutMS, maxForgedTimeoutMS)
	}
	if err := u.Forge.Verify(ctx, workspace, tool); err != nil {
		return ForgedTool{}, root.JSONValue{}, err
	}
	if u.Validation != nil {
		schema, err := root.NewJSONObject(tool.InputSchema)
		if err != nil {
			return ForgedTool{}, root.JSONValue{}, fmt.Errorf("forged tool %q has no valid input_schema; forge it again", tool.Name)
		}
		if err := u.Validation.Validate(root.ToolDefinition{Name: root.ToolName(forgedAlias(tool.Name)), Description: root.Text(tool.Description), Parameters: schema}, input); err != nil {
			return ForgedTool{}, root.JSONValue{}, fmt.Errorf("arguments do not match %s's input_schema: %v", tool.Name, err)
		}
	}
	return tool, input, nil
}

// forgedArgumentError runs, before the card, the checks of axlr_forge_tool,
// axlr_run_tool and axlr_remove_tool that change nothing: the forge's
// name, paths and args, the run's tool, files and arguments, the removal's
// registration. On 16 October 2026 four invalid forges and a run of a tool
// edited outside the console each raised a card, the person approved it
// and the console then refused the call.
func forgedArgumentError(ctx context.Context, forge ForgedToolsPort, validation ToolArgumentValidationPort, s domain.Session, tool domain.AvailableTool, arguments root.JSONValue) error {
	if forge == nil {
		return nil
	}
	var err error
	switch tool.Definition.Name {
	case HostForgeToolName:
		if forgingOff(forge) {
			return ErrForgingOff
		}
		_, _, err = parseForge(arguments)
	case HostRunToolName:
		_, _, err = HostToolUseCase{Forge: forge, Validation: validation}.prepareRun(ctx, s, arguments)
	case HostRemoveToolName:
		err = removableError(ctx, forge, s, arguments)
	default:
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s: %w", tool.Definition.Name, err)
	}
	return nil
}

// removableError checks that axlr_remove_tool names a registered tool.
func removableError(ctx context.Context, forge ForgedToolsPort, s domain.Session, arguments root.JSONValue) error {
	var args struct {
		Name string `json:"name"`
		Why  string `json:"why"`
	}
	decoder := json.NewDecoder(strings.NewReader(string(arguments.Bytes())))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&args); err != nil {
		return schemaError("axlr_remove_tool arguments must be name", err)
	} else if args.Name == "" {
		return errors.New("axlr_remove_tool arguments must be name")
	}
	tools, err := forge.List(ctx, string(s.Export().Workspace))
	if err != nil {
		return nil // the removal reports it
	}
	if _, found := findForged(tools, args.Name); !found {
		return fmt.Errorf("unknown forged tool %q; axlr_tools lists the forged tools", args.Name)
	}
	return nil
}

func localIdentity(operation string) domain.ToolIdentity {
	identity, _ := domain.NewLocalToolIdentity(operation)
	return identity
}

func findForged(tools []ForgedTool, name string) (ForgedTool, bool) {
	for _, tool := range tools {
		if tool.Name == name {
			return tool, true
		}
	}
	return ForgedTool{}, false
}

// forgedAlias is a valid tool-definition name for validating a forged tool's
// arguments; it is never offered to the model.
func forgedAlias(name string) string { return "forged_" + name }
