package axlr

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/plugins"
	"github.com/underpass-ai/AXLR/runtime"
	"github.com/underpass-ai/AXLR/tui/adapters/storage"
	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
	"os"
	osexec "os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func jsonValue(t *testing.T, s string) root.JSONValue {
	t.Helper()
	v, e := root.NewJSONObject([]byte(s))
	if e != nil {
		t.Fatal(e)
	}
	return v
}
func testManager(t *testing.T, marker string) *plugins.Manager {
	t.Helper()
	regs := []plugins.Registration{}
	for _, id := range []string{"alpha", "beta"} {
		r, e := plugins.NewRegistration(plugins.Manifest{ID: root.PluginID(id), Command: os.Args[0], Args: []string{"-test.run=^TestMCPHelper$"}, AllowTools: []root.PluginToolName{"echo"}}, []string{"AXLR_TUI_HELPER=1", "MARKER=" + marker, "IDENTITY=" + id})
		if e != nil {
			t.Fatal(e)
		}
		regs = append(regs, r)
	}
	m, e := plugins.NewManager(regs)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { m.Close() })
	return m
}
func TestToolRunnerLocalOperations(t *testing.T) {
	dir := t.TempDir()
	e, err := runtime.New(runtime.Config{Root: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	runner := ToolRunner{Executor: e}
	operations := []struct{ op, args, want string }{
		// The why is the console's: the runtime, which decodes strictly,
		// never sees it.
		{"write", `{"path":"file","content":"hello","mode":"create","why":"create the fixture"}`, "written_bytes"},
		{"read", `{"path":"file"}`, "hello"},
		{"edit", `{"path":"file","old_text":"hello","new_text":"bye","why":"change the fixture"}`, "written_bytes"},
		{"read", `{"path":"file"}`, "bye"},
		{"exec", `{"program":"/bin/echo","args":["worked"]}`, "worked"},
		// A key repeated with the same value reaches the strict runtime once
		// (20 November 2026: a local model repeated "stdin" and "args").
		{"exec", `{"program":"/bin/echo","args":["twice"],"stdin":"","args":["twice"],"stdin":""}`, "twice"},
	}
	if goruntime.GOOS == "windows" {
		arguments, err := json.Marshal(map[string]any{"program": os.Args[0], "args": []string{"-test.run=^TestExecEchoHelper$", "--", "axlr-echo-helper"}})
		if err != nil {
			t.Fatal(err)
		}
		operations[4].args = string(arguments)
		operations[5].args = strings.Replace(string(arguments), `"program"`, `"stdin":"","stdin":"","program"`, 1)
		operations[5].want = "worked"
	}
	for _, tc := range operations {
		id, _ := domain.NewLocalToolIdentity(tc.op)
		out, err := runner.Execute(context.Background(), id, jsonValue(t, tc.args))
		if err != nil || out.IsError || !strings.Contains(string(out.Content), tc.want) {
			t.Fatalf("%s: %+v %v", tc.op, out, err)
		}
	}
	if _, err := runner.Execute(context.Background(), domain.ToolIdentity{}, jsonValue(t, "{}")); err == nil {
		t.Fatal("invalid identity accepted")
	}
	id, _ := domain.NewLocalToolIdentity("read")
	out, err := runner.Execute(context.Background(), id, jsonValue(t, `{"path":"absent"}`))
	if err != nil || !out.IsError || out.Uncertain {
		t.Fatalf("%+v %v", out, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// A call cancelled before it starts is a definite failure, whether the
	// executor was free or busy (until 25 December 2026 it was uncertain).
	out, err = runner.Execute(ctx, id, jsonValue(t, `{"path":"file"}`))
	if err != nil || !out.IsError || out.Uncertain {
		t.Fatalf("%+v %v", out, err)
	}
	_, release, err := e.Reserve(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel = context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	write, _ := domain.NewLocalToolIdentity("write")
	out, err = runner.Execute(ctx, write, jsonValue(t, `{"path":"queued","mode":"create","content":"x"}`))
	if err != nil || !out.IsError || out.Uncertain || !strings.Contains(string(out.Content), "did not run") {
		t.Fatalf("%+v %v", out, err)
	}
}

// The runtime's envelope names the model's call in request_id, which the
// model cites in a repair request: Claude models never see their own call
// IDs (16 October 2026). A call without one keeps the console's constant.
func TestToolRunnerNamesTheCallInTheEnvelope(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "file"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	e, err := runtime.New(runtime.Config{Root: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	runner := ToolRunner{Executor: e}
	id, _ := domain.NewLocalToolIdentity("read")
	for _, tc := range []struct {
		ctx  context.Context
		want string
	}{
		{application.WithToolCall(context.Background(), "toolu_01AbC"), `"request_id":"toolu_01AbC"`},
		{context.Background(), `"request_id":"tui-tool"`},
		{application.WithToolCall(context.Background(), "bad\nid"), `"request_id":"tui-tool"`},
	} {
		ctx, want := tc.ctx, tc.want
		out, err := runner.Execute(ctx, id, jsonValue(t, `{"path":"file"}`))
		if err != nil || !strings.Contains(string(out.Content), want) {
			t.Fatalf("want %s in %s %v", want, out.Content, err)
		}
	}
}

func TestExecEchoHelper(t *testing.T) {
	for _, arg := range os.Args {
		if arg == "axlr-echo-helper" {
			fmt.Print("worked")
			os.Exit(0)
		}
	}
}
func TestToolRunnerMCPErrorIdentityAndDisappearance(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "gone")
	m := testManager(t, marker)
	e, err := runtime.New(runtime.Config{Root: t.TempDir(), Plugins: m})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	runner := ToolRunner{Executor: e}
	snapshot, err := (ToolCatalog{Plugins: m}).Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	pluginSnapshot := pluginTools(snapshot)
	for _, tool := range pluginSnapshot {
		id, err := ResolveTool(snapshot, tool.Definition.Name)
		if err != nil {
			t.Fatal(err)
		}
		out, err := runner.Execute(context.Background(), id, jsonValue(t, `{"n":9007199254740993}`))
		if err != nil || !out.IsError || out.Uncertain || !strings.Contains(string(out.Content), id.Plugin.PluginID.String()+":echo:9007199254740993") {
			t.Fatalf("%+v %v", out, err)
		}
	}
	if err := os.WriteFile(marker, []byte("gone"), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := runner.Execute(context.Background(), pluginSnapshot[0].Identity, jsonValue(t, "{}"))
	if err != nil || !out.IsError || out.Uncertain || !strings.Contains(string(out.Content), "unknown_plugin_tool") {
		t.Fatalf("%+v %v", out, err)
	}
	fresh, err := (ToolCatalog{Plugins: m}).Snapshot(context.Background())
	if err != nil || len(pluginTools(fresh)) != 0 {
		t.Fatalf("fresh: %+v %v", fresh, err)
	}
	if _, err := ResolveTool(snapshot, pluginSnapshot[0].Definition.Name); err != nil {
		t.Fatal("old snapshot was changed", err)
	}
	if _, err := ResolveTool(fresh, pluginSnapshot[0].Definition.Name); err == nil {
		t.Fatal("missing tool present in fresh snapshot")
	}
	id, _ := domain.NewPluginToolIdentity(root.PluginRef{PluginID: "alpha", ToolName: "hidden"})
	out, err = runner.Execute(context.Background(), id, jsonValue(t, "{}"))
	if err != nil || !out.IsError || out.Uncertain || !strings.Contains(string(out.Content), "not allowed") {
		t.Fatalf("%+v %v", out, err)
	}
	calls, err := os.ReadFile(marker + ".calls")
	if err != nil || string(calls) != "alpha:echo\nbeta:echo\n" {
		t.Fatalf("executor calls %q %v", calls, err)
	}

}
func TestMCPHelper(t *testing.T) {
	if os.Getenv("AXLR_TUI_HELPER") != "1" {
		return
	}
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		var req struct {
			ID     json.RawMessage
			Method string
			Params struct {
				Name      string
				Arguments map[string]json.RawMessage
			}
		}
		if json.Unmarshal(scanner.Bytes(), &req) != nil {
			os.Exit(2)
		}
		if len(req.ID) == 0 {
			continue
		}
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2024-11-05", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]string{"name": "test", "version": "1"}}
		case "tools/list":
			list := []any{}
			if _, err := os.Stat(os.Getenv("MARKER")); os.IsNotExist(err) {
				names := []string{"echo", "hidden"}
				if custom := os.Getenv("AXLR_TUI_TOOL_NAMES"); custom != "" {
					names = strings.Split(custom, ",")
				}
				for _, name := range names {
					list = append(list, map[string]any{"name": name, "inputSchema": map[string]any{"type": "object"}})
				}
			}
			result = map[string]any{"tools": list}
		case "tools/call":
			if marker := os.Getenv("MARKER"); marker != "" {
				f, err := os.OpenFile(marker+".calls", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
				if err != nil {
					os.Exit(3)
				}
				fmt.Fprintln(f, os.Getenv("IDENTITY")+":"+req.Params.Name)
				f.Close()
			}
			if string(req.Params.Arguments["lose_reply"]) == "true" {
				os.Exit(0)
			}
			result = map[string]any{"isError": true, "content": []any{map[string]any{"type": "text", "text": os.Getenv("IDENTITY") + ":" + req.Params.Name + ":" + string(req.Params.Arguments["n"])}}}
		default:
			result = map[string]any{}
		}
		data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
		fmt.Println(string(data))
	}
	os.Exit(0)
}

// A plugin effect followed by EOF must not become a definite result or resume the model.
func TestToolRunnerLostMCPReplyPausesPersistedTurn(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "effect")
	manager := testManager(t, marker)
	executor, err := runtime.New(runtime.Config{Root: t.TempDir(), Plugins: manager})
	if err != nil {
		t.Fatal(err)
	}
	defer executor.Close()
	snapshot, err := (ToolCatalog{Plugins: manager}).Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	session, err := domain.NewSession("0123456789abcdef0123456789abcdef", domain.Workspace(t.TempDir()), "model")
	if err != nil {
		t.Fatal(err)
	}
	if err = session.BeginTurn("run plugin", snapshot); err != nil {
		t.Fatal(err)
	}
	call := root.ToolCall{ID: "lost", Name: pluginTools(snapshot)[0].Definition.Name, Arguments: jsonValue(t, `{"lose_reply":true}`)}
	if err = session.CompleteAssistant(root.CompletionResult{Message: root.Message{Role: root.RoleAssistant, ToolCalls: []root.ToolCall{call}}}); err != nil {
		t.Fatal(err)
	}
	store, err := storage.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	model := &countingStream{}
	resolver := application.ResolveToolUseCase{Validation: NewToolArgumentValidator(), Tools: ToolRunner{Executor: executor}, Store: store, Continue: application.ContinueTurnUseCase{Models: model}}
	runErr := resolver.Execute(context.Background(), &session, call.ID, domain.DecisionApprove, nil)
	effect, err := os.ReadFile(marker + ".calls")
	if err != nil || string(effect) != "alpha:echo\n" {
		t.Fatalf("effect %q: %v", effect, err)
	}
	saved, err := store.Load(context.Background(), session.Export().ID)
	if err != nil {
		t.Fatal(err)
	}
	outcome := saved.Export().Activity[0].Outcome
	if runErr == nil || model.calls != 0 || session.Status() != domain.StatusInterrupted || saved.Status() != domain.StatusInterrupted || outcome == nil || !outcome.Uncertain || !outcome.IsError {
		t.Fatalf("lost reply: err=%v model calls=%d live=%s saved=%s outcome=%+v", runErr, model.calls, session.Status(), saved.Status(), outcome)
	}
}

type countingStream struct{ calls int }

func (m *countingStream) Stream(context.Context, root.CompletionRequest, func(root.Text) error) (root.CompletionResult, error) {
	m.calls++
	return root.CompletionResult{Message: root.Message{Role: root.RoleAssistant, Content: "incorrect automatic continuation"}}, nil
}

// A call that fails inside AXLR's plugin transport is logged with its
// plugin and tool, and its error names axlr_logs; a definite MCP error is
// the plugin's answer and is neither.
func TestToolRunnerLogsTransportFailuresAndNamesTheLog(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "effect")
	manager := testManager(t, marker)
	executor, err := runtime.New(runtime.Config{Root: t.TempDir(), Plugins: manager})
	if err != nil {
		t.Fatal(err)
	}
	defer executor.Close()
	snapshot, err := (ToolCatalog{Plugins: manager}).Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var logged []string
	trace := &executionClasses{}
	runner := ToolRunner{Executor: executor, Diagnostics: trace, LogFailure: func(line string) { logged = append(logged, line) }}
	tool := pluginTools(snapshot)[0]
	out, err := runner.Execute(context.Background(), tool.Identity, jsonValue(t, `{"lose_reply":true}`))
	if err != nil || !out.IsError || !strings.Contains(string(out.Content), "axlr_logs") {
		t.Fatalf("lost reply: %+v %v", out, err)
	}
	if len(logged) != 1 || !strings.HasPrefix(logged[0], "plugin "+tool.Identity.Plugin.PluginID.String()+" tool echo failed: internal_error: ") {
		t.Fatalf("logged = %q", logged)
	}
	out, err = runner.Execute(context.Background(), tool.Identity, jsonValue(t, `{"n":1}`))
	if err != nil || !out.IsError || strings.Contains(string(out.Content), "axlr_logs") || len(logged) != 1 {
		t.Fatalf("definite error: %+v %v logged=%q", out, err, logged)
	}
	// The trace tells the transport's failure from the plugin's answer.
	if want := []application.DiagnosticErrorClass{application.DiagnosticErrorTool, application.DiagnosticErrorToolResult}; !slices.Equal(trace.classes, want) {
		t.Fatalf("execution classes %q, want %q", trace.classes, want)
	}
}

// executionClasses keeps the class each tool execution ended with.
type executionClasses struct {
	classes []application.DiagnosticErrorClass
}

func (c *executionClasses) Record(event application.DiagnosticEvent) error {
	if event.Action == application.DiagnosticActionToolExecution && event.Stage == application.DiagnosticActionEnd {
		c.classes = append(c.classes, event.ErrorClass)
	}
	return nil
}

// On 19 December 2026 (#316) cargo test ran past local_exec's default 30 s
// and the headless turn stopped with "tool effect is uncertain; turn
// paused". A command the runtime stopped at its timeout and saw gone is a
// failed call the model reads and retries with a larger timeout_ms; the
// turn goes on, in the console as under --exec, since both resolve calls
// here. A timeout without that proof still pauses.
func TestAnExecStoppedAtItsTimeoutFailsWithoutPausingTheTurn(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("POSIX shell scenario")
	}
	executor, err := runtime.New(runtime.Config{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer executor.Close()
	var logged []string
	runner := ToolRunner{Executor: executor, LogFailure: func(line string) { logged = append(logged, line) }}
	exec, _ := domain.NewLocalToolIdentity("exec")
	out, err := runner.Execute(context.Background(), exec, jsonValue(t, `{"program":"/bin/sh","args":["-c","echo compiling; sleep 30"],"timeout_ms":200}`))
	if err != nil || !out.IsError || out.Uncertain || !strings.Contains(string(out.Content), "compiling") || !strings.Contains(string(out.Content), "larger timeout_ms") || strings.Contains(string(out.Content), "axlr_logs") {
		t.Fatalf("stopped: %+v %v", out, err)
	}
	if len(logged) != 1 {
		t.Fatalf("logged %q", logged)
	}

	snapshot, err := (ToolCatalog{}).Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	session, err := domain.NewSession("0123456789abcdef0123456789abcdef", domain.Workspace(t.TempDir()), "model")
	if err != nil {
		t.Fatal(err)
	}
	if err = session.BeginTurn("run the tests", snapshot); err != nil {
		t.Fatal(err)
	}
	call := root.ToolCall{ID: "slow", Name: "local_exec", Arguments: jsonValue(t, `{"program":"/bin/sh","args":["-c","echo compiling; sleep 30"],"timeout_ms":200}`)}
	if err = session.CompleteAssistant(root.CompletionResult{Message: root.Message{Role: root.RoleAssistant, ToolCalls: []root.ToolCall{call}}}); err != nil {
		t.Fatal(err)
	}
	store, err := storage.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	model := &countingStream{}
	resolver := application.ResolveToolUseCase{Validation: NewToolArgumentValidator(), Tools: ToolRunner{Executor: executor}, Store: store, Continue: application.ContinueTurnUseCase{Models: model}}
	runErr := resolver.Execute(context.Background(), &session, call.ID, domain.DecisionApprove, nil)
	outcome := session.Export().Activity[0].Outcome
	if runErr != nil || model.calls != 1 || outcome == nil || outcome.Uncertain || !outcome.IsError {
		t.Fatalf("turn: err=%v model calls=%d status=%s outcome=%+v", runErr, model.calls, session.Status(), outcome)
	}
}

// A child that left the process group still holding the output may be
// running: that timeout keeps its unknown effect.
func TestAnExecTimeoutWithoutProofOfTheStopStaysUncertain(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("POSIX process groups")
	}
	setsid, err := osexec.LookPath("setsid")
	if err != nil {
		t.Skip("setsid is not installed")
	}
	executor, err := runtime.New(runtime.Config{Root: t.TempDir(), Env: []string{"PATH=" + filepath.Dir(setsid) + ":/usr/bin:/bin"}})
	if err != nil {
		t.Fatal(err)
	}
	defer executor.Close()
	exec, _ := domain.NewLocalToolIdentity("exec")
	out, err := (ToolRunner{Executor: executor}).Execute(context.Background(), exec, jsonValue(t, `{"program":"/bin/sh","args":["-c","setsid sleep 4 & sleep 30"],"timeout_ms":200}`))
	if err != nil || !out.IsError || !out.Uncertain {
		t.Fatalf("escaped child: %+v %v", out, err)
	}
}
