package domain

import "testing"

// Issue #273: a shell that reads its script from stdin is judged on that
// script, as a -c string is; a shell that runs a file is not.
func TestDestructiveReasonReadsAShellScriptOnStdin(t *testing.T) {
	ws := Workspace("/home/me/repo")
	for name, tc := range map[string]struct {
		program string
		args    []string
		stdin   string
		want    string
	}{
		"bash, script on stdin":            {"bash", nil, "rm -rf /home/me/outside", RuleDeleteOutside},
		"sh -s":                            {"sh", []string{"-s", "arg"}, "rm -rf ~/keep", RuleDeleteOutside},
		"bash -euo pipefail":               {"bash", []string{"-eu", "-o", "pipefail"}, "rm -rf /tmp/other", RuleDeleteOutside},
		"bash -":                           {"bash", []string{"-"}, "git push --force origin main", RuleGitPush},
		"env bash, script on stdin":        {"env", []string{"FOO=1", "bash"}, "rm -rf /etc/x", RuleDeleteOutside},
		"a script inside the workspace":    {"bash", nil, "rm -rf build", ""},
		"bash runs a file, stdin its data": {"bash", []string{"run.sh"}, "rm -rf /home/me/outside", ""},
		"-c wins over stdin":               {"bash", []string{"-c", "ls"}, "rm -rf /home/me/outside", ""},
		"not a shell":                      {"cat", nil, "rm -rf /home/me/outside", ""},
	} {
		if got := DestructiveReasonOf(ws, false, tc.program, tc.args, tc.stdin, "", nil); got != tc.want {
			t.Errorf("%s: got %q want %q", name, got, tc.want)
		}
	}
}
