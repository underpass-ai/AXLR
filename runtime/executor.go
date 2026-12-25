package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/underpass-ai/AXLR/adapters/local"
	"github.com/underpass-ai/AXLR/application"
	"github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/dto"
)

// Executor is a serial library entrypoint for the trusted-local profile.
type Executor struct {
	files     *local.FileAdapter
	processes *local.ProcessAdapter
	config    Config
	// roots are the workspace root resolved and as configured.
	roots []string
	// turn holds one token while a request runs. A channel, not a mutex, so
	// that a request can stop waiting for its turn (25 December 2026: a call
	// queued behind a long command waited past its own deadline).
	turn chan struct{}
}

func New(c Config) (*Executor, error) {
	if c.Root == "" {
		return nil, errors.New("workspace root is required")
	}
	if c.MaxReadBytes == 0 {
		c.MaxReadBytes = hardFileBytes
	}
	if c.MaxFileBytes == 0 {
		c.MaxFileBytes = hardFileBytes
	}
	if c.MaxOutputBytes == 0 {
		c.MaxOutputBytes = hardFileBytes
	}
	if c.MaxTimeout == 0 {
		c.MaxTimeout = HardTimeout
	}
	if c.MaxReadBytes < 1 || c.MaxReadBytes > hardFileBytes || c.MaxFileBytes < 1 || c.MaxFileBytes > hardFileBytes || c.MaxOutputBytes < 1 || c.MaxOutputBytes > hardFileBytes || c.MaxTimeout < time.Millisecond || c.MaxTimeout > HardTimeout {
		return nil, errors.New("profile limits exceed trusted-local bounds")
	}
	for _, v := range c.Env {
		k, _, ok := strings.Cut(v, "=")
		if !ok || k == "" || strings.ContainsAny(k, "\x00=") || strings.ContainsRune(v, '\x00') {
			return nil, errors.New("invalid child environment")
		}
	}
	configured, err := filepath.Abs(c.Root)
	if err != nil {
		return nil, err
	}
	path, err := filepath.EvalSymlinks(c.Root)
	if err != nil {
		return nil, err
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("workspace root is not a directory")
	}
	files, err := local.NewFileAdapter(path)
	if err != nil {
		return nil, err
	}
	c.Root = path
	c.Env = append([]string{}, c.Env...)
	if c.Sandbox != nil {
		sandbox := *c.Sandbox
		sandbox.Writable = append([]string(nil), sandbox.Writable...)
		c.Sandbox = &sandbox
	}
	roots := []string{path}
	if configured != path {
		roots = append(roots, configured)
	}
	return &Executor{files: files, processes: &local.ProcessAdapter{Root: path, Env: c.Env, Sandbox: c.Sandbox}, config: c, roots: roots, turn: make(chan struct{}, 1)}, nil
}
func (e *Executor) Close() error {
	e.turn <- struct{}{}
	defer func() { <-e.turn }()
	return e.files.Close()
}

type reservedTurn struct{}

// Reserve waits for this executor's turn and holds it until release, for the
// requests made with the context it returns. A caller that reserves first can
// time a request from when it starts instead of when it was queued, and knows
// from the error, ctx's own, that nothing ran. Those requests are made one at
// a time.
func (e *Executor) Reserve(ctx context.Context) (reserved context.Context, release func(), err error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if ctx.Value(reservedTurn{}) == e {
		return ctx, func() {}, nil
	}
	select {
	case e.turn <- struct{}{}:
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
	return context.WithValue(ctx, reservedTurn{}, e), sync.OnceFunc(func() { <-e.turn }), nil
}

// Execute never interprets request_id as an idempotency key.
func (e *Executor) Execute(ctx context.Context, req dto.Request) dto.Response {
	return e.inTurn(ctx, req, e.processes)
}

// ExecuteConfined is Execute with a command run under sandbox instead of
// the configured one; nil runs it unconfined. One executor serves several
// executions, each under its own sandbox.
func (e *Executor) ExecuteConfined(ctx context.Context, req dto.Request, sandbox *local.Sandbox) dto.Response {
	return e.inTurn(ctx, req, &local.ProcessAdapter{Root: e.config.Root, Env: e.config.Env, Sandbox: sandbox})
}

// inTurn runs a request once no other runs. One cancelled while it waits is
// answered by execute as any other cancelled before its execution.
func (e *Executor) inTurn(ctx context.Context, req dto.Request, processes *local.ProcessAdapter) dto.Response {
	if _, release, err := e.Reserve(ctx); err == nil {
		defer release()
	}
	return e.execute(ctx, req, processes)
}

func (e *Executor) execute(ctx context.Context, req dto.Request, processes *local.ProcessAdapter) dto.Response {
	start := time.Now()
	r := dto.Response{ProtocolVersion: ProtocolVersion, RequestID: req.RequestID, Tool: req.Tool, StartedAt: start.UTC(), Status: "completed"}
	mapper := RequestMapper{MaxReadBytes: e.config.MaxReadBytes, MaxFileBytes: e.config.MaxFileBytes, MaxOutputBytes: e.config.MaxOutputBytes, MaxTimeout: e.config.MaxTimeout, Roots: e.roots}
	command, err := mapper.Map(req)
	var result any
	listingBytes := 0
	if err == nil {
		if ctx.Err() != nil {
			err = &domain.Fault{Status: "cancelled", Code: "cancelled", Message: "request cancelled before execution"}
		} else {
			switch c := command.(type) {
			case domain.ReadCommand:
				result, err = (application.ReadUseCase{Files: e.files}).Execute(c)
			case domain.WriteCommand:
				result, err = (application.WriteUseCase{Files: e.files, MaxFileBytes: e.config.MaxFileBytes}).Execute(c)
			case domain.EditCommand:
				result, err = (application.EditUseCase{Files: e.files, MaxFileBytes: e.config.MaxFileBytes}).Execute(c)
			case domain.ExecCommand:
				result, err = (application.ExecUseCase{Processes: processes}).Execute(ctx, c)
			case domain.SearchCommand:
				listingBytes = int(c.MaxBytes)
				result, err = (application.SearchUseCase{Files: e.files}).Execute(ctx, c)
			case domain.ListCommand:
				listingBytes = int(c.MaxBytes)
				result, err = (application.ListUseCase{Files: e.files}).Execute(ctx, c)
			case domain.PluginListCommand:
				if e.config.Plugins == nil {
					err = domain.Reject("plugins_unavailable", "plugins are not configured")
				} else {
					result, err = (application.ListPluginToolsUseCase{Plugins: e.config.Plugins}).Execute(ctx, c)
				}
			case domain.PluginCall:
				if e.config.Plugins == nil {
					err = domain.Reject("plugins_unavailable", "plugins are not configured")
				} else {
					result, err = (application.CallPluginToolUseCase{Plugins: e.config.Plugins}).Execute(ctx, c)
				}
			}
		}
	} else {
		err = domain.Reject("invalid_request", err.Error())
	}
	if err != nil {
		var fault *domain.Fault
		var stopped *domain.ExecTimedOut
		if errors.As(err, &stopped) {
			// A definite end: the output comes back with the error, and
			// the message says the one thing that changes the outcome
			// (19 December 2026, #316: cargo test cut at the default 30 s).
			r.Status = "timed_out"
			next := fmt.Sprintf("To let it finish, run it again with a larger timeout_ms, at most %d", e.config.MaxTimeout.Milliseconds())
			if time.Duration(stopped.After) >= e.config.MaxTimeout {
				next = fmt.Sprintf("It had the longest timeout_ms allowed, %d: run a narrower command, or split the work", e.config.MaxTimeout.Milliseconds())
			}
			r.Error = &dto.Failure{Code: "timeout", Message: stopped.Error() + "; stdout and stderr hold its output until then. " + next}
			output := (ResponseMapper{}).Map(stopped.Result).(dto.ExecOutput)
			output.TimedOut = true
			r.Output = output
		} else if errors.Is(err, context.DeadlineExceeded) {
			r.Status = "timed_out"
			r.Error = &dto.Failure{Code: "timeout", Message: "plugin request timed out; prior effects may remain"}
		} else if errors.Is(err, context.Canceled) {
			r.Status = "cancelled"
			r.Error = &dto.Failure{Code: "cancelled", Message: "plugin request cancelled; prior effects may remain"}
		} else if errors.As(err, &fault) {
			r.Status = fault.Status
			r.Error = &dto.Failure{Code: fault.Code, Message: fault.Message}
		} else {
			r.Status = "failed"
			r.Error = &dto.Failure{Code: "internal_error", Message: err.Error()}
		}
	} else {
		r.Output = (ResponseMapper{ListingBytes: listingBytes}).Map(result)
	}
	r.FinishedAt = time.Now().UTC()
	r.DurationMS = time.Since(start).Milliseconds()
	return r
}
