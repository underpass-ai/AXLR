package domain

import (
	"encoding/json"
	"path"
	"strings"

	axlr "github.com/underpass-ai/AXLR/domain"
)

// requiredFormMark is in every reason a require_prefix rule gives, and
// tells ForbiddenOutcome the command may run in the required form.
const requiredFormMark = " must run as: "

// maxPrefixDepth bounds how many shell strings deep the judge reads; a
// deeper one is refused.
const maxPrefixDepth = 8

// The judge reads a command as its words, the program first, and holds
// every word that names a rule's program to the rule: the prefix's words
// must come right before it. A word anywhere counts, not only the
// program's, so a wrapper the judge does not know (strace cargo, xargs
// cargo, timeout 60 cargo) is refused without a list of wrappers; the
// price is that `grep -rn cargo .` is refused too, and local_search finds
// the text. Once the program runs in the required form the rest of the
// words are its own arguments.
//
// It also reads what the command hands to a shell: the -c string of sh,
// bash, dash, zsh and ksh, wherever in the command (xargs sh -c, find
// -exec bash -c), a shell's script on stdin, flock -c, su -c, runuser -c,
// script -c, env -S and watch's command line, each judged as a string of
// its own. What it cannot read it refuses: an interpreter (python -c,
// perl -e, fish -c, …) whose code names the program, and in a string the
// constructs listed in judgeCommand. A script file, a Makefile or a
// program's configuration is not read: a rule judges command lines.

// shells are the POSIX shells whose strings the judge reads.
var prefixShells = map[string]bool{"sh": true, "bash": true, "dash": true, "zsh": true, "ksh": true, "mksh": true, "ash": true, "rbash": true, "yash": true, "posh": true, "lksh": true, "oksh": true, "pdksh": true, "loksh": true}

// prefixInterpreters run code in a language the judge does not read:
// other shells, and the scripting languages a model reaches for to run a
// command.
var prefixInterpreters = map[string]bool{"fish": true, "csh": true, "tcsh": true, "nu": true, "pwsh": true, "powershell": true, "xonsh": true, "elvish": true, "rc": true, "es": true, "osh": true, "ysh": true, "python": true, "python2": true, "python3": true, "pypy": true, "pypy3": true, "perl": true, "ruby": true, "node": true, "nodejs": true, "deno": true, "bun": true, "php": true, "lua": true, "luajit": true, "rscript": true, "julia": true, "tclsh": true, "awk": true, "gawk": true, "mawk": true, "nawk": true, "busybox": true, "sed": true, "cmd": true}

// prefixWrappers run the command their arguments name. After one, a word
// the string does not spell (a variable, a pattern) may be the program,
// and a shell with no script reads the pipe.
var prefixWrappers = map[string]bool{"env": true, "nice": true, "nohup": true, "time": true, "timeout": true, "sudo": true, "doas": true, "stdbuf": true, "setsid": true, "ionice": true, "chrt": true, "taskset": true, "command": true, "builtin": true, "xargs": true, "parallel": true, "flock": true, "strace": true, "ltrace": true, "unbuffer": true, "chronic": true, "nsenter": true, "unshare": true, "chroot": true, "firejail": true, "bwrap": true, "systemd-run": true, "runuser": true, "su": true, "numactl": true, "cgexec": true, "prlimit": true, "setpriv": true, "faketime": true, "valgrind": true, "perf": true, "find": true, "watch": true, "entr": true, "sg": true, "pkexec": true, "torsocks": true, "proxychains": true, "proxychains4": true, "script": true, "caffeinate": true}

// prefixBuiltins change what the words after them run, or run text the
// judge does not see as a command: refused in a string under a rule.
var prefixBuiltins = map[string]bool{"eval": true, "exec": true, "source": true, ".": true, "alias": true, "trap": true, "enable": true, "function": true}

// prefixKeywords open, close or join commands.
var prefixKeywords = map[string]bool{"if": true, "then": true, "else": true, "elif": true, "fi": true, "do": true, "done": true, "while": true, "until": true, "esac": true, "{": true, "}": true, "!": true, "time": true}

// prefixRefusal is why a command breaks a rule: the rule it breaks, or
// none when it cannot be read and so may break any.
type prefixRefusal struct {
	rule   *PrefixRule
	what   string
	detail string
}

type prefixJudge struct{ rules []PrefixRule }

// judgePrefixes is the reason a local_exec call breaks a rule, "" when it
// keeps every one.
func judgePrefixes(rules []PrefixRule, arguments axlr.JSONValue) string {
	j := prefixJudge{rules: rules}
	program, args, stdin, ok := execCommand(arguments)
	if !ok {
		return j.reason(&prefixRefusal{what: "its program, args or stdin are not text", detail: "local_exec"})
	}
	words := append([]string{program}, args...)
	if strings.ContainsAny(program, " \t\n") {
		// A command line sent as the program, which a tolerant session
		// splits (normalizeExec): judged as a string too.
		if refusal := j.script(program, 1); refusal != nil {
			return j.reason(refusal)
		}
	}
	return j.reason(j.words(words, &stdin, 0))
}

// execCommand reads local_exec's program, args and stdin; ok is false
// when one of them is not what the runtime takes.
func execCommand(arguments axlr.JSONValue) (string, []string, string, bool) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(arguments.Bytes(), &fields) != nil {
		return "", nil, "", false
	}
	var program, stdin string
	var args []string
	if json.Unmarshal(fields["program"], &program) != nil {
		return "", nil, "", false
	}
	if raw, present := fields["args"]; present && json.Unmarshal(raw, &args) != nil {
		return "", nil, "", false
	}
	if raw, present := fields["stdin"]; present && json.Unmarshal(raw, &stdin) != nil {
		return "", nil, "", false
	}
	return program, args, stdin, true
}

func (j prefixJudge) reason(refusal *prefixRefusal) string {
	if refusal == nil {
		return ""
	}
	if refusal.rule != nil {
		return refusal.rule.Program + requiredFormMark + refusal.rule.Form() + " (" + refusal.what + ": " + snippet(refusal.detail) + ")"
	}
	forms := make([]string, 0, len(j.rules))
	for _, rule := range j.rules {
		forms = append(forms, rule.Program+requiredFormMark+rule.Form())
	}
	return strings.Join(forms, "; ") + " (the console cannot read this command to tell, " + refusal.what + ": " + snippet(refusal.detail) + ")"
}

// snippet is a command for a reason: on one line, at most 120 characters.
func snippet(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if runes := []rune(text); len(runes) > 120 {
		return string(runes[:119]) + "…"
	}
	return text
}

// words judges one command as its words, the program first. stdin is the
// command's input when the judge knows it (the call's), nil inside a
// string, where a shell that reads its input runs what the string does
// not say.
func (j prefixJudge) words(words []string, stdin *string, depth int) *prefixRefusal {
	if len(words) == 0 {
		return nil
	}
	wrapped := inTable(prefixWrappers, words[0])
	line := strings.Join(words, " ")
	for i := 0; i < len(words); i++ {
		for k := range j.rules {
			rule := &j.rules[k]
			if !namesProgram(words[i], rule.Program) {
				continue
			}
			if rule.precedes(words, i) {
				return nil // what follows is the program's own arguments
			}
			return &prefixRefusal{rule: rule, what: "this command runs " + rule.Program + " without it", detail: line}
		}
		run := i == 0 || wrapped
		base := strings.ToLower(baseName(words[i]))
		rest := words[i+1:]
		switch {
		case inTable(prefixShells, base):
			script, at, fromInput := shellInvocation(rest)
			switch {
			case at >= 0:
				if refusal := j.script(script, depth+1); refusal != nil {
					return refusal
				}
				i += at + 1 // the words after the string are its $0, $1, …
			case fromInput && run && stdin == nil:
				return &prefixRefusal{what: "a shell that reads its script from its input", detail: line}
			case fromInput && run:
				input := *stdin
				stdin = nil
				if refusal := j.script(input, depth+1); refusal != nil {
					return refusal
				}
			}
		case inTable(prefixInterpreters, base) && run:
			code := strings.Join(rest, " ")
			if stdin != nil {
				code += " " + *stdin
			}
			if rule := j.named(code); rule != nil {
				return &prefixRefusal{rule: rule, what: base + " runs code the console does not read, and it names " + rule.Program, detail: line}
			}
		case base == "watch":
			var command []string
			for _, word := range rest {
				if !strings.HasPrefix(word, "-") {
					command = append(command, word)
				}
			}
			if refusal := j.script(strings.Join(command, " "), depth+1); refusal != nil {
				return refusal
			}
		case base == "flock" || base == "su" || base == "runuser" || base == "script" || base == "env":
			for _, script := range runnerStrings(base, rest) {
				if refusal := j.script(script, depth+1); refusal != nil {
					return refusal
				}
			}
		case (base == "xargs" || base == "parallel") && run && stdin != nil:
			// Their input becomes the command's words.
			if rule := j.named(*stdin); rule != nil {
				return &prefixRefusal{rule: rule, what: base + " takes the words it runs from its input, and the input names " + rule.Program, detail: line}
			}
		}
	}
	return nil
}

// named is the rule whose program the text names anywhere, without case.
func (j prefixJudge) named(text string) *PrefixRule {
	lower := strings.ToLower(text)
	for k := range j.rules {
		if strings.Contains(lower, strings.ToLower(j.rules[k].Program)) {
			return &j.rules[k]
		}
	}
	return nil
}

// script judges a shell string, every simple command of it.
func (j prefixJudge) script(script string, depth int) *prefixRefusal {
	if depth > maxPrefixDepth {
		return &prefixRefusal{what: "shell strings nested too deep", detail: script}
	}
	commands, err := readScript(script)
	if err != nil {
		return &prefixRefusal{what: err.Error(), detail: script}
	}
	for _, command := range commands {
		if refusal := j.command(command, depth); refusal != nil {
			return refusal
		}
	}
	return nil
}

// command judges one simple command of a string. Refused, since the
// string does not say what runs: a variable, a pattern or a placeholder
// as the program, or behind a wrapper where it may be the program; a
// pattern that may match the program anywhere; eval, exec, source, .,
// alias, trap, enable and function, which run text or rename commands.
func (j prefixJudge) command(command []scriptWord, depth int) *prefixRefusal {
	line := commandLine(command)
	head := 0
	for head < len(command) && (prefixKeywords[command[head].text] || shellAssignment(command[head].text)) {
		head++
	}
	if head == len(command) {
		return nil
	}
	if first := command[head].text; first == "for" || first == "select" || first == "case" {
		// A loop's or a case's words are no command; the commands they
		// run follow a separator. Their words are still held to the rules.
		return j.words(commandTexts(command[head+1:]), nil, depth)
	}
	for {
		word := command[head]
		switch {
		case word.expands:
			return &prefixRefusal{what: "a variable as the program", detail: line}
		case word.pattern:
			return &prefixRefusal{what: "a pattern as the program", detail: line}
		case strings.Contains(word.text, "{}"):
			return &prefixRefusal{what: "a placeholder as the program", detail: line}
		case prefixBuiltins[word.text]:
			return &prefixRefusal{what: word.text + ", which runs text as commands or redefines them", detail: line}
		}
		if (word.text != "command" && word.text != "builtin") || head+1 == len(command) {
			break
		}
		head++
		for head+1 < len(command) && strings.HasPrefix(command[head].text, "-") {
			head++
		}
	}
	wrapped := inTable(prefixWrappers, command[head].text)
	for _, word := range command[head+1:] {
		if wrapped && (word.expands || word.pattern) {
			return &prefixRefusal{what: "a variable or a pattern behind " + baseName(command[head].text) + ", which may be the program", detail: line}
		}
		if word.pattern {
			// An argument that may expand to the program's name, as
			// /usr/bin/car?o. A variable alone is an argument's value,
			// and a bare * would hold the program only where a file of
			// that name lies, so neither is held against the command.
			if rule := j.matchedBy(word.glob); rule != nil {
				return &prefixRefusal{rule: rule, what: "a pattern that may name " + rule.Program, detail: line}
			}
		}
	}
	return j.words(commandTexts(command[head:]), nil, depth)
}

// matchedBy is the rule whose program a word's pattern may expand to, by
// its last segment, without case.
func (j prefixJudge) matchedBy(glob string) *PrefixRule {
	last := strings.ToLower(glob[strings.LastIndex(glob, "/")+1:])
	if strings.Trim(last, "*") == "" {
		return nil
	}
	for k := range j.rules {
		program := strings.ToLower(j.rules[k].Program)
		for _, name := range []string{program, program + ".exe"} {
			if matched, err := path.Match(last, name); matched || err != nil {
				return &j.rules[k]
			}
		}
	}
	return nil
}

// shellInvocation reads a shell's arguments past its options: the -c
// string and where it stands (at is -1 without one), or whether it reads
// its script from stdin (-s, or no script file).
func shellInvocation(args []string) (string, int, bool) {
	command, fromInput := false, false
	i := 0
	for ; i < len(args); i++ {
		arg := args[i]
		if arg == "--" || arg == "-" {
			i++
			break
		}
		if len(arg) < 2 || (arg[0] != '-' && arg[0] != '+') {
			break
		}
		switch {
		case arg == "-o" || arg == "+o" || arg == "-O" || arg == "+O" || arg == "--rcfile" || arg == "--init-file":
			i++ // the option's value
		case arg[1] == '-':
		case arg[0] == '-':
			command = command || strings.ContainsRune(arg[1:], 'c')
			fromInput = fromInput || strings.ContainsRune(arg[1:], 's')
		}
	}
	if command {
		if i < len(args) {
			return args[i], i, false
		}
		return "", -1, false
	}
	return "", -1, fromInput || i >= len(args)
}

// runnerStrings are the command strings a runner hands to a shell:
// flock, su, runuser and script take -c or --command, env -S or
// --split-string a line it splits into a command.
func runnerStrings(base string, args []string) []string {
	short, long := "-c", "--command"
	if base == "env" {
		short, long = "-S", "--split-string"
	}
	var out []string
	for i, arg := range args {
		switch {
		case (arg == short || arg == long) && i+1 < len(args):
			out = append(out, args[i+1])
		case strings.HasPrefix(arg, long+"="):
			out = append(out, strings.TrimPrefix(arg, long+"="))
		case base == "env" && strings.HasPrefix(arg, "-S") && len(arg) > 2:
			out = append(out, arg[2:])
		}
	}
	return out
}

// baseName is a command word's base name, without .exe, as the tables
// above spell it.
func baseName(word string) string {
	base := word[strings.LastIndexAny(word, `/\`)+1:]
	if len(base) > 4 && strings.EqualFold(base[len(base)-4:], ".exe") {
		base = base[:len(base)-4]
	}
	return base
}

// inTable reports a command word in one of the tables above: by its base
// name without case, and without a version (python3.12, lua5.4).
func inTable(table map[string]bool, word string) bool {
	base := strings.ToLower(baseName(word))
	return table[base] || table[strings.TrimRight(base, "0123456789.")]
}

// shellAssignment is a NAME=value word before a command.
func shellAssignment(word string) bool {
	eq := strings.IndexByte(word, '=')
	if eq <= 0 {
		return false
	}
	name := strings.TrimSuffix(word[:eq], "+")
	for i, c := range name {
		if !(c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || i > 0 && c >= '0' && c <= '9') {
			return false
		}
	}
	return name != ""
}

func commandTexts(command []scriptWord) []string {
	out := make([]string, 0, len(command))
	for _, word := range command {
		out = append(out, word.text)
	}
	return out
}

func commandLine(command []scriptWord) string {
	return strings.Join(commandTexts(command), " ")
}
