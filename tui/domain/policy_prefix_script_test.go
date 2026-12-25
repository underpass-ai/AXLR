package domain

import (
	"reflect"
	"strings"
	"testing"
)

// The reader takes the quotes off as sh does and splits the string into
// its simple commands, without the files of its redirections.
func TestReadScriptWords(t *testing.T) {
	for name, tc := range map[string]struct {
		script string
		want   [][]string
	}{
		"quotes":                 {`a "b\"c" 'd'"e"`, [][]string{{"a", `b"c`, "de"}}},
		"escapes in quotes":      {"echo \"\\$x \\` \\\\ \\q\"", [][]string{{"echo", "$x ` \\ \\q"}}},
		"a lone dollar":          {"echo $ end", [][]string{{"echo", "$", "end"}}},
		"a trailing backslash":   {`a\`, [][]string{{`a\`}}},
		"a continued quote":      {"\"a\\\nb\"", [][]string{{"ab"}}},
		"empty quotes":           {`'' x`, [][]string{{"", "x"}}},
		"separators":             {"a;b&c|d\ne&&f||g", [][]string{{"a"}, {"b"}, {"c"}, {"d"}, {"e"}, {"f"}, {"g"}}},
		"subshells":              {"(a) ((b))", [][]string{{"a"}, {"b"}}},
		"redirections":           {"cmd >&2 2>/dev/null >| f <> g &>h &>>i x", [][]string{{"cmd", "x"}}},
		"a descriptor-like word": {"a1>f b", [][]string{{"a1", "b"}}},
		"a lone brace":           {"{ a {b c; }", [][]string{{"{", "a", "{b", "c"}, {"}"}}},
		"a bracket":              {"[ -f x ] [[ y ]]", [][]string{{"[", "-f", "x", "]", "[[", "y", "]]"}}},
		"a carriage return":      {"a\rb", [][]string{{"a\rb"}}},
	} {
		t.Run(name, func(t *testing.T) {
			commands, err := readScript(tc.script)
			if err != nil {
				t.Fatal(err)
			}
			var got [][]string
			for _, command := range commands {
				got = append(got, commandTexts(command))
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// What a word may expand to: a variable is marked as such, an unquoted
// pattern as a pattern, a quoted one stands for itself.
func TestReadScriptMarksExpansions(t *testing.T) {
	for name, tc := range map[string]struct {
		script           string
		expands, pattern bool
		glob             string
	}{
		"a name":              {"$HOME", true, false, "*"},
		"braces":              {"${A}b", true, false, "*b"},
		"a positional":        {`"$1"`, true, false, "*"},
		"a special":           {"$@", true, false, "*"},
		"a star":              {"c*o", false, true, "c*o"},
		"a quoted star":       {`"c*o"`, false, false, `c\*o`},
		"a bracket class":     {"[c]argo", false, true, "[c]argo"},
		"a quoted bracket":    {`'[c]'`, false, false, `\[c\]`},
		"a brace expansion":   {"{car,x}go", false, true, "*go"},
		"a sequence":          {"x{1..3}", false, true, "x*"},
		"empty braces":        {"{}", false, false, "{}"},
		"an unclosed brace":   {"{a,b", false, false, "{a,b"},
		"a variable and glob": {"$D/car*", true, true, "*/car*"},
	} {
		t.Run(name, func(t *testing.T) {
			commands, err := readScript(tc.script)
			if err != nil || len(commands) != 1 || len(commands[0]) != 1 {
				t.Fatalf("commands = %v, %v", commands, err)
			}
			word := commands[0][0]
			if word.expands != tc.expands || word.pattern != tc.pattern || word.glob != tc.glob {
				t.Fatalf("word = %+v", word)
			}
		})
	}
}

// What the reader does not follow it refuses, naming the construct.
func TestReadScriptRefusesWhatItDoesNotFollow(t *testing.T) {
	for script, what := range map[string]string{
		"a `b`":          "command substitution",
		`"a $(b)"`:       "command substitution",
		"a $(b)":         "command substitution",
		"a \"`b`\"":      "command substitution",
		"$'x'":           "ANSI-C",
		`$"x"`:           "translated",
		"${X":            "unbalanced braces",
		"${X$(y)}":       "nested",
		"${X'y'}":        "nested",
		"cmd >":          "redirection without its file",
		"cmd > ;":        "redirection without its file",
		"cmd <<EOF":      "here-doc",
		"cmd <<<x":       "here-doc",
		"a <(b)":         "process substitution",
		"a >(b)":         "process substitution",
		"a >>(b)":        "process substitution",
		"f () { a; }":    "function",
		"'a":             "unbalanced quotes",
		`"a`:             "unbalanced quotes",
		`"a\`:            "unbalanced quotes",
		"{a,'b'}":        "brace expansion with quotes",
		"x{a,$b}y":       "brace expansion with quotes",
		"echo {\"a,b}\"": "brace expansion with quotes",
	} {
		t.Run(script, func(t *testing.T) {
			_, err := readScript(script)
			if err == nil || !strings.Contains(err.Error(), what) {
				t.Fatalf("err = %v, want %q", err, what)
			}
		})
	}
}

// A refusal's command is shown on one line and cut at 120 characters.
func TestPrefixRefusalSnippet(t *testing.T) {
	if got := snippet("a\n\tb"); got != "a b" {
		t.Fatalf("snippet = %q", got)
	}
	long := snippet(strings.Repeat("x", 200))
	if runes := []rune(long); len(runes) != 120 || !strings.HasSuffix(long, "…") {
		t.Fatalf("snippet = %q", long)
	}
}

// Shell options before the string, the string after --, a -c without its
// string, and runners' strings in their long spellings.
func TestShellInvocationAndRunnerStrings(t *testing.T) {
	for name, tc := range map[string]struct {
		args   []string
		script string
		at     int
		mode   shellMode
	}{
		"-c":               {[]string{"-c", "x"}, "x", 1, shellString},
		"long options":     {[]string{"--norc", "--rcfile", "r", "-c", "x"}, "x", 4, shellString},
		"plus options":     {[]string{"+o", "posix", "-c", "x"}, "x", 3, shellString},
		"o in a cluster":   {[]string{"-euo", "pipefail", "-c", "x"}, "x", 3, shellString},
		"-c without one":   {[]string{"-c"}, "", -1, shellStringMissing},
		"a file":           {[]string{"build.sh"}, "", -1, shellFile},
		"a file after --":  {[]string{"--", "build.sh"}, "", -1, shellFile},
		"stdin with -s":    {[]string{"-s", "a"}, "", -1, shellInput},
		"stdin with none":  {nil, "", -1, shellInput},
		"stdin with a -":   {[]string{"-"}, "", -1, shellInput},
		"/dev/stdin":       {[]string{"/dev/stdin"}, "", -1, shellInput},
		"-c after options": {[]string{"-e", "-c", "-u", "x", "y"}, "x", 3, shellString},
	} {
		t.Run(name, func(t *testing.T) {
			script, at, mode := shellInvocation(tc.args)
			if script != tc.script || at != tc.at || mode != tc.mode {
				t.Fatalf("got %q %d %v", script, at, mode)
			}
		})
	}
	strings := func(base string, args []string) []string {
		var out []string
		for _, at := range runnerStrings(base, args) {
			out = append(out, args[at.word][at.from:])
		}
		return out
	}
	if got := strings("flock", []string{"/l", "--command=a", "--command", "b", "-c", "c"}); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Fatalf("flock strings = %q", got)
	}
	if got := strings("script", []string{"-qc", "a", "-cb", "/dev/null"}); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("script strings = %q", got)
	}
	if got := strings("env", []string{"-Sa b", "--split-string=c", "-iS", "d"}); !reflect.DeepEqual(got, []string{"a b", "c", "d"}) {
		t.Fatalf("env strings = %q", got)
	}
}

// Numbers a wrapper takes before the command: a count, a duration.
func TestPrefixDuration(t *testing.T) {
	for word, want := range map[string]bool{"60": true, "1.5": true, "10s": true, "2h": true, "": false, "s": false, "1ss": false, "KILL": false, "1.x": false, ".5": false} {
		if got := duration(word); got != want {
			t.Errorf("duration(%q) = %v", word, got)
		}
	}
}

// The replace string and program of an xargs.
func TestXargsCommand(t *testing.T) {
	for name, tc := range map[string]struct {
		args             []string
		replace, program string
	}{
		"-I R":      {[]string{"-I", "X", "X", "t"}, "X", "X"},
		"-I{}":      {[]string{"-I{}", "cp", "{}", "d"}, "{}", "cp"},
		"-i":        {[]string{"-i", "{}"}, "{}", "{}"},
		"-iR":       {[]string{"-iR", "R"}, "R", "R"},
		"--replace": {[]string{"--replace=Z", "-n", "1", "Z"}, "Z", "Z"},
		"--":        {[]string{"--", "-x"}, "", "-x"},
		"none":      {[]string{"-0"}, "", ""},
		"-- alone":  {[]string{"--"}, "", ""},
		"long flag": {[]string{"--replace", "{}"}, "{}", "{}"},
	} {
		t.Run(name, func(t *testing.T) {
			if replace, program := xargsCommand(tc.args); replace != tc.replace || program != tc.program {
				t.Fatalf("got %q %q", replace, program)
			}
		})
	}
}
