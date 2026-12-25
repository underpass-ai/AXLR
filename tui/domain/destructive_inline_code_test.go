package domain

import "testing"

// Issue #273: python3 -c "… shutil.rmtree('<outside>')" ran without a card
// under autonomy, where rm -rf of the same path asked.
func TestInlineCodeThatDeletesOutsideAsks(t *testing.T) {
	ws := Workspace("/home/me/repo")
	type call struct {
		program string
		args    []string
		stdin   string
	}
	c := func(program string, args ...string) call { return call{program: program, args: args} }
	sh := func(script string) call { return c("bash", "-c", script) }
	asks := map[string]call{
		"rmtree":                 c("python3", "-c", "import shutil; shutil.rmtree('/home/me/outside/keep')"),
		"a versioned python":     c("/usr/bin/python3.12", "-c", `import os; os.remove("/etc/x")`),
		"the code attached":      c("python3", "-cimport os; os.unlink('/etc/x')"),
		"options before -c":      c("python3", "-I", "-c", "import os; os.rmdir('/srv/x')"),
		"pathlib":                c("python3", "-c", "from pathlib import Path; Path('/home/me/x').unlink()"),
		"the home directory":     c("python3", "-c", "import os,shutil; shutil.rmtree(os.path.expanduser('~') + '/x')"),
		"Path.home":              c("python3", "-c", "from pathlib import Path; (Path.home() / 'x').unlink()"),
		"environ HOME":           c("python3", "-c", "import os; os.remove(os.environ['HOME'] + '/x')"),
		"climbing out":           c("python3", "-c", "import shutil; shutil.rmtree('../other')"),
		"the parent itself":      c("python3", "-c", "import shutil; shutil.rmtree('..')"),
		"the root":               c("python3", "-c", "import shutil; shutil.rmtree('/')"),
		"the path as argument":   c("python3", "-c", "import sys,shutil; shutil.rmtree(sys.argv[1])", "/home/me/x"),
		"imported by name":       c("python3", "-c", "from os import remove; remove('/etc/x')"),
		"moved away":             c("python3", "-c", "import os; os.rename('/etc/x', 'x')"),
		"a shell inside":         c("python3", "-c", "import os; os.system('rm -rf /home/me/x')"),
		"subprocess":             c("python3", "-c", `import subprocess; subprocess.run(["rm", "-rf", "/home/me/x"])`),
		"perl":                   c("perl", "-e", `unlink "/tmp/a/x"; rmdir "/tmp/a"`),
		"perl, clustered":        c("perl", "-lne", `unlink "/etc/$_"`),
		"node":                   c("node", "-e", `require("fs").rmSync("/home/me/x", {recursive: true})`),
		"node --eval":            c("node", "--eval", `fs.promises.rm('/home/me/x')`),
		"ruby":                   c("ruby", "-e", `require "fileutils"; FileUtils.rm_rf("/home/me/x")`),
		"php":                    c("php", "-r", `unlink('/etc/x');`),
		"on stdin":               {"python3", nil, "import shutil\nshutil.rmtree('/home/me/x')\n"},
		"on stdin with a dash":   {"python3", []string{"-"}, "import os\nos.remove('/etc/x')\n"},
		"behind sudo":            c("sudo", "python3", "-c", "import os; os.remove('/etc/x')"),
		"behind timeout":         c("timeout", "60", "python3", "-c", "import os; os.remove('/etc/x')"),
		"in a shell string":      sh(`python3 -c "import shutil; shutil.rmtree('/home/me/x')"`),
		"escaped quotes":         sh(`python3 -c "import shutil; shutil.rmtree(\"/home/me/x\")"`),
		"a heredoc":              sh("cd sub && python3 - <<'EOF'\nimport shutil\nshutil.rmtree('/home/me/x')\nEOF"),
		"a heredoc with no dash": sh("python3 <<EOF\nimport os\nos.remove('/etc/x')\nEOF"),
		"through a pipe":         sh(`echo "import os; os.remove('/etc/x')" | python3`),
	}
	for name, tc := range asks {
		if got := DestructiveReasonOf(ws, false, tc.program, tc.args, tc.stdin, "", nil); got != RuleDeleteOutside {
			t.Errorf("%s: got %q, want a card", name, got)
		}
		if got := DestructiveReasonOf(ws, false, tc.program, tc.args, tc.stdin, "", []string{RuleGitPush}); got != "" {
			t.Errorf("%s: got %q with the rule off", name, got)
		}
	}
	passes := map[string]call{
		"no deletion":                c("python3", "-c", "print(open('/etc/hosts').read())"),
		"a program by its path":      c("python3", "-c", "import subprocess; subprocess.run(['/usr/bin/git', 'status'])"),
		"a deletion inside":          c("python3", "-c", "import shutil; shutil.rmtree('build')"),
		"the workspace by its path":  c("python3", "-c", "import shutil; shutil.rmtree('/home/me/repo/build')"),
		"a temporary directory":      c("python3", "-c", "import tempfile,shutil; d=tempfile.mkdtemp(); shutil.rmtree(d)"),
		"a list's remove":            c("python3", "-c", "x=[1]; x.remove(1); print(open('/etc/hosts').read())"),
		"a column renamed":           c("python3", "-c", "import pandas as p; p.read_csv('/data/a.csv').rename(columns={'a': 'b'})"),
		"a division and a comment":   c("node", "-e", "fs.unlinkSync('a'); let x = 4 / 2 // half"),
		"a script file":              c("python3", "clean.py", "/home/me/x"),
		"an ellipsis":                c("python3", "-c", "import os; print('...'); os.remove('a')"),
		"a module":                   c("python3", "-m", "unittest"),
		"a file, the name in a grep": sh("grep -rn 'os.remove(' /srv/lib; python3 run.py"),
		"code beside another path":   sh(`ls /etc; python3 -c "print(1)"`),
		"no interpreter":             c("grep", "-e", "os.remove('/etc/x')", "a.py"),
	}
	for name, tc := range passes {
		if got := DestructiveReasonOf(ws, false, tc.program, tc.args, tc.stdin, "", nil); got != "" {
			t.Errorf("%s: got %q, want no card", name, got)
		}
	}
	// The command's own /tmp is discarded with it, as for rm.
	if got := DestructiveReasonOf(ws, true, "python3", []string{"-c", "import os; os.remove('/tmp/x')"}, "", "", nil); got != "" {
		t.Errorf("a private /tmp: got %q", got)
	}
}
