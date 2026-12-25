package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A message that comes after the last step and takes the run past the
// context cap is answered in a successor, as the run's prompt would be;
// until 25 December 2026 the run failed there with its work done.
func TestExecAnswersALateMessagePastTheCap(t *testing.T) {
	env := cliEnv(t)
	settings := filepath.Join(env["HOME"], ".config", "axlr", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte(`{"version":1,"prompt_tokens":30000}`), 0o600); err != nil {
		t.Fatal(err)
	}
	steerPath := filepath.Join(t.TempDir(), "steer.jsonl")
	long := strings.Repeat("hi ", 14000)
	if err := os.WriteFile(steerPath, []byte("late "+long+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bodies := bodiesModel(t, answerChunk)
	code, stdout, stderr := execRun(t, env, "--root", t.TempDir(), "--model", "test/model", "--exec", "first "+long, "--steer-file", steerPath, "--json")
	if code != execCompleted || len(*bodies) != 2 {
		t.Fatalf("code=%d requests=%d stderr=%.600s", code, len(*bodies), stderr)
	}
	if strings.Count((*bodies)[1], "hi ") > 15000 || !strings.Contains((*bodies)[1], "late hi") || !strings.Contains((*bodies)[1], "This session continues session") {
		t.Fatal("the successor takes the late message and the handoff, not the history")
	}
	if result := execResult(t, stdout); result.Status != "completed" {
		t.Fatalf("%+v", result)
	}
}

// A blank prompt asks the model nothing, and an empty one does not open the
// console in a script.
func TestExecRefusesABlankPrompt(t *testing.T) {
	env := cliEnv(t)
	calls := scriptedModel(t, answerChunk)
	for _, prompt := range []string{"", "  \n"} {
		code, _, stderr := execRun(t, env, "--root", t.TempDir(), "--model", "test/model", "--exec", prompt)
		if code == 0 || *calls != 0 || !strings.Contains(stderr, "--exec needs a prompt") {
			t.Fatalf("%q: code=%d requests=%d stderr=%s", prompt, code, *calls, stderr)
		}
	}
}

// An unknown session is named, not its file.
func TestAnUnknownSessionIsNamed(t *testing.T) {
	env := cliEnv(t)
	code, _, stderr := execRun(t, env, "--root", t.TempDir(), "--model", "test/model", "--session", strings.Repeat("a", 32), "--exec", "hola")
	if code == 0 || !strings.Contains(stderr, "is not saved on this machine") || strings.Contains(stderr, "no such file") {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
}
