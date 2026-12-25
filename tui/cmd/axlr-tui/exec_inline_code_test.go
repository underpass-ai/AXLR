package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// Under the widest approval level a deletion outside the workspace written
// as an interpreter's code stops for a decision, as rm does (issue #273).
func TestExecAsksBeforeInlineCodeDeletesOutside(t *testing.T) {
	env, workspace := cliEnv(t), t.TempDir()
	outside := filepath.Join(t.TempDir(), "keep")
	if err := os.MkdirAll(outside, 0700); err != nil {
		t.Fatal(err)
	}
	arguments, _ := json.Marshal(map[string]any{"program": "python3", "args": []string{"-c", "import shutil; shutil.rmtree('" + filepath.ToSlash(outside) + "')"}, "why": "The person asked for it."})
	chunk, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"tool_calls": []any{map[string]any{"index": 0, "id": "exec-1", "type": "function", "function": map[string]any{"name": "local_exec", "arguments": string(arguments)}}}}, "finish_reason": "tool_calls"}}})
	scriptedModel(t, string(chunk), answerChunk)
	code, _, stderr := execRun(t, env, "--root", workspace, "--model", "test/model", "--exec", "delete it", "--approve", "all")
	if code != execNeedsDecision {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("the directory outside the workspace is gone: %v", err)
	}
}
