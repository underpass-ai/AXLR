package local

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/underpass-ai/AXLR/domain"
)

type ProcessAdapter struct {
	Root string
	Env  []string
	// Sandbox confines every process; nil runs them unconfined.
	Sandbox *Sandbox
}

func (a *ProcessAdapter) Run(ctx context.Context, c domain.ExecCommand) (domain.ExecResult, error) {
	cwd, err := a.workspaceCwd(string(c.Cwd))
	if err != nil {
		return domain.ExecResult{}, err
	}
	if ctx.Err() != nil {
		return domain.ExecResult{}, &domain.Fault{Status: "cancelled", Code: "cancelled", Message: "request cancelled before process start"}
	}
	if a.Sandbox != nil {
		if err := a.Sandbox.refusal(); err != nil {
			return domain.ExecResult{}, err
		}
	}
	program, err := a.resolveProgram(string(c.Program), cwd)
	if err != nil {
		return domain.ExecResult{}, err
	}
	args := []string(c.Args)
	env := append([]string{}, a.Env...)
	finish := done
	if a.Sandbox != nil {
		l, err := a.Sandbox.launch(a.Root, cwd, program, args)
		if err != nil {
			return domain.ExecResult{}, err
		}
		program, args, finish = l.program, l.args, l.finish
		env = append(env, l.env...)
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(c.Timeout))
	defer cancel()
	cmd := exec.CommandContext(runCtx, program, args...)
	cmd.Dir = cwd
	cmd.Env = env
	cmd.Stdin = strings.NewReader(string(c.Stdin))
	capture := &capture{budget: int(c.OutputLimit)}
	cmd.Stdout = streamWriter{c: capture}
	cmd.Stderr = streamWriter{c: capture, stderr: true}
	configureProcess(cmd)
	// The kill's own result is part of the proof that a timed-out tree is
	// gone; Wait reads it after the watcher that ran it has finished.
	kill, killErr := cmd.Cancel, errNotKilled
	cmd.Cancel = func() error {
		killErr = kill()
		return killErr
	}
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		finish(false)
		return domain.ExecResult{}, domain.Fail("start_failed", err.Error())
	}
	err = cmd.Wait()
	// Wait ran past the deadline by less than WaitDelay only if every
	// holder of stdout and stderr closed it on its own: the timer that
	// would close them for Wait starts after the kill, at the deadline or
	// later. Exec drops the ErrWaitDelay of a killed process, so the time
	// is what tells.
	deadline, _ := runCtx.Deadline()
	outputClosed := time.Since(deadline) < cmd.WaitDelay
	// The program exited successfully but a process it left in the background
	// still held stdout or stderr. Kill that process group and report the
	// program's result; output written after the pipes closed is lost.
	outputCut := errors.Is(err, exec.ErrWaitDelay)
	if outputCut {
		_ = killProcessTree(cmd)
		err = nil
	}
	// What the sandbox has to say, such as the destinations its egress
	// proxy refused, ends the command's stderr.
	note, released := finish(outputCut || runCtx.Err() != nil)
	if note != "" {
		_, _ = (streamWriter{c: capture, stderr: true}).Write([]byte(note))
	}
	if ctx.Err() != nil {
		return domain.ExecResult{}, &domain.Fault{Status: "cancelled", Code: "cancelled", Message: "process cancelled; prior effects may remain"}
	}
	if runCtx.Err() == context.DeadlineExceeded {
		killed := killErr == nil || errors.Is(killErr, os.ErrProcessDone)
		if !killed || !outputClosed || !released || cmd.ProcessState == nil {
			return domain.ExecResult{}, &domain.Fault{Status: "timed_out", Code: "timeout", Message: "process timed out; prior effects may remain"}
		}
		stdout, stderr, captured, discarded := capture.finish()
		return domain.ExecResult{}, &domain.ExecTimedOut{After: c.Timeout, Result: domain.ExecResult{ExitCode: cmd.ProcessState.ExitCode(), Stdout: stdout, Stderr: stderr, CapturedBytes: captured, DiscardedBytes: discarded, Truncated: discarded > 0}}
	}
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		return domain.ExecResult{}, domain.Fail("process_error", err.Error())
	}
	code := 0
	if exitErr != nil {
		code = exitErr.ExitCode()
	} else if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	stdout, stderr, captured, discarded := capture.finish()
	return domain.ExecResult{ExitCode: code, Stdout: stdout, Stderr: stderr, CapturedBytes: captured, DiscardedBytes: discarded, Truncated: discarded > 0 || outputCut}, nil
}

// errNotKilled is the kill's result until the timeout or a cancellation
// runs it.
var errNotKilled = errors.New("the process was not killed")

func (a *ProcessAdapter) workspaceCwd(p string) (string, error) {
	if p == "" {
		p = "."
	}
	resolved, err := filepath.EvalSymlinks(filepath.Join(a.Root, p))
	if err != nil {
		return "", fileError(err)
	}
	rel, err := filepath.Rel(a.Root, resolved)
	if err != nil {
		return "", fileError(err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", domain.Reject("invalid_path", "cwd escapes workspace")
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", fileError(err)
	}
	if !info.IsDir() {
		return "", domain.Reject("invalid_path", "cwd is not a directory")
	}
	return resolved, nil
}
func (a *ProcessAdapter) resolveProgram(program, cwd string) (string, error) {
	if filepath.IsAbs(program) {
		return program, nil
	}
	if strings.ContainsRune(program, filepath.Separator) {
		return filepath.Join(cwd, program), nil
	}
	if a.Sandbox != nil && a.Sandbox.Container != nil {
		// A bare name is the image's to find, on its own PATH.
		return program, nil
	}
	pathValue := ""
	for _, v := range a.Env {
		if pathEnvironment(v) {
			pathValue = v[len("PATH="):]
		}
	}
	for _, dir := range filepath.SplitList(pathValue) {
		if !filepath.IsAbs(dir) {
			continue
		}
		for _, candidate := range programCandidates(filepath.Join(dir, program)) {
			info, err := os.Stat(candidate)
			if err == nil && executableFile(candidate, info) {
				return candidate, nil
			}
		}
	}
	return "", domain.Fail("start_failed", fmt.Sprintf("program %q not found in configured PATH", program))
}
