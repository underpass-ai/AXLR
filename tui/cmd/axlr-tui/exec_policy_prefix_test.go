package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// localExecChunk is a model's local_exec call with the arguments given.
func localExecChunk(id, program string, args []string) string {
	arguments, _ := json.Marshal(map[string]any{"program": program, "args": args, "why": "The person asked for the file."})
	call, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"tool_calls": []any{map[string]any{"index": 0, "id": id, "type": "function", "function": map[string]any{"name": "local_exec", "arguments": string(arguments)}}}}, "finish_reason": "tool_calls"}}})
	return string(call)
}

// The --policy file's local_exec.require_prefix, end to end: a command
// without the wrapper, here inside bash -c, is refused outside the model
// even under --approve all, the call is forbidden in the result, the
// model reads the required form and is told to run it again in that form;
// the same command behind the wrapper runs.
func TestExecRefusesACommandWithoutItsRequiredPrefix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("bash and flock are POSIX tools")
	}
	shell, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	env := cliEnv(t)
	env["PATH"] = os.Getenv("PATH")
	workspace := t.TempDir()
	lock := filepath.Join(t.TempDir(), "build.lock")
	policy := writePolicy(t, `{"policy": {"level": "act-within-policy", "tools": {}, "local_exec": {"require_prefix": [{"program": "touch", "prefix": ["flock", "`+lock+`"]}]}}}`)
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	var bodies []string
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		data, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(data))
		chunk := answerChunk
		if len(bodies) == 1 {
			chunk = localExecChunk("exec-1", shell, []string{"-c", "cd . && touch made-by-exec"})
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("data: " + chunk + "\n\ndata: [DONE]\n\n")), Header: make(http.Header)}, nil
	})
	code, stdout, stderr := execRun(t, env, "--root", workspace, "--model", "test/model", "--exec", "make the file", "--approve", "all", "--policy", policy, "--json")
	if code != execCompleted {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(workspace, "made-by-exec")); err == nil {
		t.Fatal("the command ran without its prefix")
	}
	result := execResult(t, stdout)
	if len(result.Calls) != 1 || result.Calls[0].Status != "forbidden" {
		t.Fatalf("%+v", result)
	}
	if len(bodies) != 2 || !strings.Contains(bodies[1], "touch must run as: flock "+lock+" touch …") || !strings.Contains(bodies[1], "run it again in the required form") {
		t.Fatalf("the model did not read the required form: %s", bodies[len(bodies)-1])
	}
	if _, err := exec.LookPath("flock"); err != nil {
		return
	}
	scriptedModel(t, localExecChunk("exec-2", shell, []string{"-c", "cd . && flock " + lock + " touch made-by-exec"}), answerChunk)
	code, stdout, stderr = execRun(t, env, "--root", workspace, "--model", "test/model", "--exec", "make the file", "--approve", "all", "--policy", policy, "--json")
	if result := execResult(t, stdout); code != execCompleted || len(result.Calls) != 1 || result.Calls[0].Status != "completed" {
		t.Fatalf("code=%d stderr=%s %+v", code, stderr, result)
	}
	if _, err := os.Stat(filepath.Join(workspace, "made-by-exec")); err != nil {
		t.Fatalf("the wrapped command did not run: %v", err)
	}
}

// A require_prefix rule the contract does not allow stops the run before
// any request.
func TestExecRefusesAnInvalidRequirePrefix(t *testing.T) {
	env := cliEnv(t)
	calls := scriptedModel(t, answerChunk)
	for name, policy := range map[string]string{
		"empty prefix":  `{"level":"act-within-policy","tools":{},"local_exec":{"require_prefix":[{"program":"cargo","prefix":[]}]}}`,
		"empty program": `{"level":"act-within-policy","tools":{},"local_exec":{"require_prefix":[{"program":"","prefix":["flock","/l"]}]}}`,
		"empty list":    `{"level":"act-within-policy","tools":{},"local_exec":{"require_prefix":[]}}`,
	} {
		code, _, stderr := execRun(t, env, "--root", t.TempDir(), "--model", "test/model", "--exec", "say done", "--policy", writePolicy(t, policy))
		if code != execFailed || !strings.Contains(stderr, "--policy") || *calls != 0 {
			t.Fatalf("%s: code=%d calls=%d stderr=%s", name, code, *calls, stderr)
		}
	}
}
