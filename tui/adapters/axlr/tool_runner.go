package axlr

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/underpass-ai/AXLR/adapters/local"
	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/dto"
	"github.com/underpass-ai/AXLR/runtime"
	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// ToolRunner delegates validation and effects to AXLR. It never retries a call.
type ToolRunner struct {
	Executor    *runtime.Executor
	Diagnostics application.DiagnosticPort
	// KMPGuideRoot is the plugin directory of the connected KMP engine,
	// whose guide assets a store without a guide is synced from.
	KMPGuideRoot string
	// LogFailure, when set, records a call that failed inside AXLR or its
	// plugin transport in the console's app log, whose reader axlr_logs the
	// failure then names.
	LogFailure func(string)
	// Confine turns an execution's sandbox into the runtime's, for the
	// commands of a session that has one; without it such a command is
	// refused, never run unconfined.
	Confine func(domain.ExecutionSandbox) (*local.Sandbox, error)
}

// logHint ends the message of a failure the app log recorded.
const logHint = " (the console log may say more: axlr_logs)"

func (r ToolRunner) Execute(ctx context.Context, id domain.ToolIdentity, args root.JSONValue) (out domain.ToolOutcome, returnErr error) {
	ctx, span := application.StartDiagnosticSpan(ctx, r.Diagnostics, application.DiagnosticActionToolExecution, application.DiagnosticEvent{Bytes: len(args.Bytes())})
	responseClass := application.DiagnosticErrorNone
	defer func() {
		class := responseClass
		if class == application.DiagnosticErrorNone && (returnErr != nil || out.Uncertain) {
			class = application.DiagnosticErrorTool
		} else if class == application.DiagnosticErrorNone && out.IsError {
			// The call answered with a failure (a refusal, an MCP
			// is_error, a non-zero exit): not the machinery's.
			class = application.DiagnosticErrorToolResult
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			class = application.DiagnosticErrorCancelled
		} else if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			class = application.DiagnosticErrorTimeout
		}
		span.End(class)
	}()
	if err := id.Validate(); err != nil {
		return domain.ToolOutcome{}, err
	}
	if r.Executor == nil {
		return domain.ToolOutcome{}, errors.New("tool executor is required")
	}
	if _, err := root.NewJSONObject(args.Bytes()); err != nil {
		return domain.ToolOutcome{}, err
	}
	// The why is the console's: the runtime decodes a local tool's
	// arguments strictly and would refuse it.
	request := dto.Request{ProtocolVersion: runtime.ProtocolVersion, RequestID: requestID(ctx), Tool: id.LocalOperation, Arguments: canonicalArguments(application.StripWhy(args).Bytes())}
	if id.Kind == domain.ToolKindPlugin {
		request.Tool = "plugins.call"
		encoded, err := json.Marshal(dto.PluginCallArgs{PluginID: id.Plugin.PluginID.String(), ToolName: id.Plugin.ToolName.String(), Arguments: canonicalArguments(args.Bytes())})
		if err != nil {
			return domain.ToolOutcome{}, err
		}
		request.Arguments = encoded
	}
	reserved, release, err := r.Executor.Reserve(ctx)
	if err != nil {
		// Cancelled while another command ran: it never started, so its
		// effect is known. Until 25 December 2026 it was reported uncertain.
		return notStarted(request, err)
	}
	defer release()
	ctx = reserved
	change := r.prepareChange(ctx, id, args)
	response := r.execute(ctx, id, request)
	if response.Status == "timed_out" {
		responseClass = application.DiagnosticErrorTimeout
	} else if response.Status == "cancelled" {
		responseClass = application.DiagnosticErrorCancelled
	} else if response.Error != nil && response.Error.Code == "internal_error" {
		responseClass = application.DiagnosticErrorTool
	}
	// A command the runtime stopped at its timeout and saw gone ended as
	// definitely as one that exited non-zero: the model reads its output
	// and can run it again with a larger timeout_ms. On 19 December 2026
	// (#316) cargo test cut at the default 30 s paused a headless turn as
	// uncertain. The console, --exec and the service all classify here, so
	// none of them pauses on it; any other timeout keeps its unknown effect.
	process, ran := response.Output.(dto.ExecOutput)
	stopped := id.Kind == domain.ToolKindLocal && id.LocalOperation == "exec" && response.Status == "timed_out" && ran && process.TimedOut
	out = domain.ToolOutcome{IsError: response.Status != "completed", Uncertain: (response.Status == "timed_out" && !stopped) || response.Status == "cancelled"}
	out.Change = completedChange(change, response)
	// The root DTO maps unclassified plugin transport/protocol errors to
	// failed/internal_error, including a lost reply after an effect. It carries
	// no execution-stage proof, so retain uncertainty for that case. Rejected
	// requests establish nonexecution; completed MCP is_error results are definite.
	if id.Kind == domain.ToolKindPlugin && response.Status == "failed" && response.Error != nil && response.Error.Code == "internal_error" {
		out.Uncertain = true
	}
	if r.LogFailure != nil && response.Error != nil && (response.Error.Code == "internal_error" || response.Status == "timed_out") {
		target := "local_" + id.LocalOperation
		if id.Kind == domain.ToolKindPlugin {
			target = "plugin " + id.Plugin.PluginID.String() + " tool " + id.Plugin.ToolName.String()
		}
		r.LogFailure(target + " " + response.Status + ": " + response.Error.Code + ": " + response.Error.Message)
		// A stopped command's message already says what to do next.
		if !stopped {
			failure := *response.Error
			failure.Message += logHint
			response.Error = &failure
		}
	}
	if plugin, ok := response.Output.(dto.PluginCallOutput); ok {
		out.IsError = out.IsError || plugin.IsError
	}
	if ran {
		out.IsError = out.IsError || process.ExitCode != 0
	}
	content, err := json.Marshal(response)
	if err != nil {
		return domain.ToolOutcome{}, err
	}
	out.Content, err = root.NewText(r.namedGuideRoot(id, string(content)))
	return out, err
}

// Reserve waits for the turn of the executor, which runs one request at a
// time, and holds it for the calls made with the context it returns: the
// caller's deadline can count from when its call starts.
func (r ToolRunner) Reserve(ctx context.Context) (context.Context, func(), error) {
	if r.Executor == nil {
		return nil, nil, errors.New("tool executor is required")
	}
	return r.Executor.Reserve(ctx)
}

// notStarted is the outcome of a call that never had its turn.
func notStarted(request dto.Request, cause error) (domain.ToolOutcome, error) {
	now := time.Now().UTC()
	content, err := json.Marshal(dto.Response{ProtocolVersion: runtime.ProtocolVersion, RequestID: request.RequestID, Tool: request.Tool, Status: "cancelled", StartedAt: now, FinishedAt: now, Error: &dto.Failure{Code: "cancelled", Message: "the call did not run: it was cancelled before it started: " + cause.Error()}})
	return domain.ToolOutcome{Content: root.Text(content), IsError: true}, err
}

// execute runs the request, a command of an execution with a sandbox under
// that sandbox; a sandbox that cannot be had here refuses the command
// before it starts.
func (r ToolRunner) execute(ctx context.Context, id domain.ToolIdentity, request dto.Request) dto.Response {
	sandbox, confined := application.ExecutionSandboxOf(ctx)
	if !confined || id.Kind != domain.ToolKindLocal || id.LocalOperation != "exec" {
		return r.Executor.Execute(ctx, request)
	}
	err := errors.New("this runtime cannot confine an execution's commands")
	var runtimeSandbox *local.Sandbox
	if r.Confine != nil {
		runtimeSandbox, err = r.Confine(sandbox)
	}
	if err != nil {
		now := time.Now().UTC()
		return dto.Response{ProtocolVersion: runtime.ProtocolVersion, RequestID: request.RequestID, Tool: request.Tool, Status: "rejected", StartedAt: now, FinishedAt: now, Error: &dto.Failure{Code: "sandbox_unavailable", Message: "the execution's sandbox is unavailable, so the command did not run: " + err.Error()}}
	}
	return r.Executor.ExecuteConfined(ctx, request, runtimeSandbox)
}

// namedGuideRoot fills the plugin root into KMP's answer for a store
// without a guide: it names `kmp-mcp guide sync --plugin-root <plugin-root>`
// and the console knows which directory that is. The sync must run with
// the engine stopped, so the console cannot run it for the model.
func (r ToolRunner) namedGuideRoot(id domain.ToolIdentity, content string) string {
	if r.KMPGuideRoot == "" || id.Kind != domain.ToolKindPlugin || id.Plugin.PluginID != "kmp" {
		return content
	}
	escaped, err := json.Marshal(r.KMPGuideRoot)
	if err != nil {
		return content
	}
	// The answer is JSON, which writes < and > as \u003c and \u003e; the
	// path goes in as a JSON string without its quotes.
	path := string(escaped[1 : len(escaped)-1])
	content = strings.ReplaceAll(content, `\u003cplugin-root\u003e`, path)
	return strings.ReplaceAll(content, "<plugin-root>", path)
}

// requestID names the model's call in the runtime's envelope, where the
// model reads the ID it cites in a repair request.
func requestID(ctx context.Context) string {
	if call, ok := application.ToolCallOf(ctx); ok {
		if _, err := root.NewRequestID(string(call)); err == nil {
			return string(call)
		}
	}
	return application.UnnamedRequestID
}
