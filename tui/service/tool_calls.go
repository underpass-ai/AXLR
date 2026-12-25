package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	root "github.com/underpass-ai/AXLR/domain"
	axlrruntime "github.com/underpass-ai/AXLR/runtime"
	"github.com/underpass-ai/AXLR/tui/domain"
)

type toolCall struct {
	ID                string              `json:"call_id"`
	Owner             string              `json:"owner"`
	Tool              string              `json:"tool"`
	Identity          domain.ToolIdentity `json:"identity"`
	Args              json.RawMessage     `json:"arguments"`
	Status            string              `json:"status"`
	Revision          uint64              `json:"revision"`
	Decision          string              `json:"decision,omitempty"`
	Approver          string              `json:"approver,omitempty"`
	DecisionRequestID string              `json:"decision_request_id,omitempty"`
	Result            *domain.ToolOutcome `json:"result,omitempty"`
	// Install is the catalog tool this call installs; nil for a tool's
	// call.
	Install *catalogInstall `json:"install,omitempty"`
}

// actor is who the audit names for a call's run.
func (c toolCall) actor() string {
	if c.Approver != "" {
		return c.Approver
	}
	return c.Owner
}

// shown is the status a client reads: a call approved and not yet begun runs
// already for whoever decided it. The stored one tells recovery whether the
// tool may have started.
func (c toolCall) shown() string {
	if c.Status == "pending_approval" && c.Decision == "approve" {
		return "running"
	}
	return c.Status
}

// notStarted ends an approved call the service stopped before it began. Until
// 25 December 2026 one that waited behind another command ended uncertain,
// which asks an operator to look for an effect it cannot have had.
func (c *toolCall) notStarted() {
	c.Status = "cancelled"
	c.Result = &domain.ToolOutcome{Content: "the service stopped before this call started; it did not run", IsError: true}
}

type callStore struct {
	mu  sync.Mutex
	dir string
}

func newCallStore(dir string) (*callStore, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	return &callStore{dir: dir}, nil
}

func (s *callStore) path(id string) string { return filepath.Join(s.dir, id+".json") }

func (s *callStore) Load(id string) (toolCall, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read(id)
}

func (s *callStore) read(id string) (toolCall, error) {
	data, err := os.ReadFile(s.path(id))
	if err != nil {
		return toolCall{}, err
	}
	var call toolCall
	if err := json.Unmarshal(data, &call); err != nil {
		return toolCall{}, err
	}
	if call.ID != id {
		return toolCall{}, errors.New("call ID mismatch")
	}
	return call, nil
}

func (s *callStore) Save(call toolCall) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := domain.NewSessionID(call.ID); err != nil {
		return err
	}
	if prior, err := s.read(call.ID); err == nil {
		if prior.Owner != call.Owner || prior.Tool != call.Tool || prior.Revision+1 != call.Revision {
			return errors.New("invalid call transition")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	} else if call.Revision != 1 {
		return errors.New("new call must have revision 1")
	}
	data, err := json.Marshal(call)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(s.dir, ".call-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), s.path(call.ID)); err != nil {
		return err
	}
	d, err := os.Open(s.dir)
	if err != nil {
		return err
	}
	err = syncDirectoryFile(d)
	d.Close()
	return err
}

// Recover preserves unknown effects for inspection without retrying them.
func (s *callStore) Recover() error {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		id := entry.Name()[:len(entry.Name())-5]
		if _, err := domain.NewSessionID(id); err != nil {
			continue
		}
		call, err := s.Load(id)
		if err != nil {
			return err
		}
		switch {
		case call.Status == "running":
			call.Status = "uncertain"
			call.Result = &domain.ToolOutcome{Content: "execution state after restart is unknown", IsError: true, Uncertain: true}
		case call.Status == "pending_approval" && call.Decision == "approve":
			// It is saved as running before its tool starts: this one waited.
			call.notStarted()
		default:
			continue
		}
		call.Revision++
		if err := s.Save(call); err != nil {
			return err
		}
	}
	return nil
}

const (
	directCallTimeout = 30 * time.Second
	// directCallMargin lets a local exec hit its own timeout, stop its process
	// tree and report timed_out before the service abandons the call.
	directCallMargin = 10 * time.Second
)

// directCallDeadline bounds one direct call. A local exec gets its timeout_ms,
// or the runtime's 30 s default, capped at the runtime's hard limit, plus a
// margin. Other tools, and anything shorter, keep 30 s.
func directCallDeadline(call toolCall) time.Duration {
	if call.Identity.Kind != domain.ToolKindLocal || call.Identity.LocalOperation != "exec" {
		return directCallTimeout
	}
	var args struct {
		TimeoutMS int64 `json:"timeout_ms"`
	}
	timeout := directCallTimeout
	if json.Unmarshal(call.Args, &args) == nil && args.TimeoutMS > 0 {
		timeout = time.Duration(args.TimeoutMS) * time.Millisecond
	}
	timeout = min(timeout, axlrruntime.HardTimeout) + directCallMargin
	return max(timeout, directCallTimeout)
}

// toolReserver is a tool executor that runs one call at a time and lets a
// caller wait for its turn apart from the call, whose deadline then counts
// from its start.
type toolReserver interface {
	Reserve(context.Context) (context.Context, func(), error)
}

// reserveTools waits for the executor's turn, for as long as the calls before
// take: each has its own deadline. An installation runs no tool.
func (s *Server) reserveTools(call toolCall) (context.Context, func(), error) {
	if executor, ok := s.deps.Tools.(toolReserver); ok && call.Install == nil {
		return executor.Reserve(s.root)
	}
	return s.root, func() {}, s.root.Err()
}

// cancelUnstarted ends an approved call that was still waiting when the
// service stopped.
func (s *Server) cancelUnstarted(id string) {
	lock := s.callLock(id)
	lock.Lock()
	defer lock.Unlock()
	call, err := s.calls.Load(id)
	if err != nil || call.Status != "pending_approval" || call.Decision != "approve" {
		return
	}
	call.notStarted()
	call.Revision++
	if s.audit.Append(auditRecord{Principal: call.actor(), RequestID: call.DecisionRequestID, Action: "tool_call.result", Tool: call.Tool, Decision: call.Decision, Status: call.Status, CallID: call.ID}) == nil {
		_ = s.calls.Save(call)
	}
}

func (s *Server) runDirectCall(id string) {
	select {
	case s.directSlots <- struct{}{}:
	case <-s.root.Done():
		s.cancelUnstarted(id)
		return
	}
	defer func() { <-s.directSlots }()
	call, err := s.calls.Load(id)
	if err != nil {
		return
	}
	turn, release, err := s.reserveTools(call)
	if err != nil {
		s.cancelUnstarted(id)
		return
	}
	defer release()
	lock := s.callLock(id)
	lock.Lock()
	defer lock.Unlock()
	if call, err = s.calls.Load(id); err != nil {
		return
	}
	if call.Status != "pending_approval" || call.Decision != "approve" {
		return
	}
	// A persisted uncertain checkpoint prevents automatic replay after a crash.
	call.Status = "running"
	call.Revision++
	call.Result = &domain.ToolOutcome{Content: "tool execution started; effect unknown", IsError: true, Uncertain: true}
	actor := call.actor()
	// The execute record is synced before the call is reported as running.
	if s.audit.Append(auditRecord{Principal: actor, RequestID: call.DecisionRequestID, Action: "tool_call.execute", Tool: call.Tool, Decision: call.Decision, Status: call.Status, CallID: call.ID}) != nil {
		return
	}
	if s.calls.Save(call) != nil {
		return
	}
	ctx, cancel := context.WithTimeout(turn, directCallDeadline(call))
	defer cancel()
	args, err := root.NewJSONObject(call.Args)
	if err != nil {
		return
	}
	if s.deps.Tools == nil {
		return
	}
	result, runErr := s.executeDirect(ctx, call, args)
	if runErr != nil {
		result = domain.ToolOutcome{Content: "tool execution failed; effect unknown", IsError: true, Uncertain: true}
	}
	if result.Uncertain {
		call.Status = "uncertain"
	} else if result.IsError {
		call.Status = "failed"
	} else {
		call.Status = "completed"
	}
	call.Result = &result
	call.Revision++
	// The result record is synced before the outcome becomes visible. If either
	// write fails the call stays running, and restart recovery marks it uncertain.
	if s.audit.Append(auditRecord{Principal: actor, RequestID: call.DecisionRequestID, Action: "tool_call.result", Tool: call.Tool, Decision: call.Decision, Status: call.Status, CallID: call.ID}) != nil {
		return
	}
	_ = s.calls.Save(call)
}
