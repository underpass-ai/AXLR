package domain

import (
	"path/filepath"
	"strings"
)

// A wrapper runs the command it is given: the rules judge that command.
// Until 25 December 2026 only sudo, doas, env, nice, time and nohup were
// known in a direct call, so {"program":"timeout","args":["60","git",
// "push"]} ran without a card under autonomy, and so did env -S "rm -rf
// ~/x" and sudo FOO=1 rm.

// commandWrapper is how a program names the command it runs.
type commandWrapper struct {
	// values are the options that take the next word as their value:
	// "nice -n 10 rm" runs rm, not 10 (read as the program until 14
	// October 2026).
	values map[string]bool
	// operands are the words between the options and the command:
	// timeout's duration, flock's file.
	operands int
	// environment: NAME=value words may precede the command.
	environment bool
}

func options(names ...string) map[string]bool {
	set := make(map[string]bool, len(names))
	for _, name := range names {
		set[name] = true
	}
	return set
}

var commandWrappers = map[string]commandWrapper{
	"sudo":        {values: options("-u", "-g", "-C", "-D", "-h", "-p", "-r", "-t", "-T", "-U", "--user", "--group", "--chdir", "--host", "--prompt", "--role", "--type", "--other-user", "--close-from", "--command-timeout"), environment: true},
	"doas":        {values: options("-u", "-C"), environment: true},
	"env":         {values: options("-u", "-C", "--unset", "--chdir"), environment: true},
	"nice":        {values: options("-n", "--adjustment")},
	"time":        {values: options("-f", "-o", "--format", "--output")},
	"nohup":       {},
	"timeout":     {values: options("-k", "-s", "--kill-after", "--signal"), operands: 1},
	"gtimeout":    {values: options("-k", "-s", "--kill-after", "--signal"), operands: 1},
	"setsid":      {},
	"stdbuf":      {values: options("-i", "-o", "-e", "--input", "--output", "--error")},
	"unbuffer":    {},
	"ionice":      {values: options("-c", "-n", "-p", "-P", "-u", "--class", "--classdata")},
	"chrt":        {values: options("-T", "-P", "-D"), operands: 1},
	"taskset":     {operands: 1},
	"flock":       {values: options("-w", "-E", "--timeout", "--wait", "--conflict-exit-code"), operands: 1},
	"chroot":      {operands: 1},
	"busybox":     {},
	"toybox":      {},
	"command":     {},
	"builtin":     {},
	"exec":        {values: options("-a")},
	"caffeinate":  {values: options("-t", "-w")},
	"pkexec":      {values: options("--user")},
	"runuser":     {values: options("-u", "-g", "-G", "--user", "--group", "--supp-group")},
	"strace":      {values: options("-e", "-o", "-p", "-s", "-u", "-E", "-P", "-a", "-b", "-I", "-O", "-S", "-X")},
	"ltrace":      {values: options("-e", "-o", "-p", "-s", "-u", "-a", "-l", "-n")},
	"systemd-run": {values: options("-u", "-p", "-t", "-H", "-M", "-E", "--unit", "--property", "--slice", "--description", "--setenv", "--uid", "--gid", "--nice", "--working-directory", "--host", "--machine")},
	"unshare":     {values: options("-S", "-G", "-R", "-w", "--setuid", "--setgid", "--root", "--wd")},
	"nsenter":     {values: options("-t", "-S", "-G", "--target", "--setuid", "--setgid")},
	"xvfb-run":    {values: options("-e", "-f", "-n", "-p", "-s", "--error-file", "--auth-file", "--server-num", "--server-args")},
	"faketime":    {operands: 1},
}

// unwrapPrivilege strips every wrapper in front of a command.
func unwrapPrivilege(program string, args []string) (string, []string) {
	for {
		next, rest, wrapped := unwrapOnce(program, args)
		if !wrapped {
			return program, args
		}
		program, args = next, rest
	}
}

// unwrapOnce is the program one wrapper runs and its arguments; wrapped
// is false when program is no wrapper or runs nothing.
func unwrapOnce(program string, args []string) (string, []string, bool) {
	base := filepath.Base(program)
	wrapper, known := commandWrappers[base]
	if !known || len(args) == 0 {
		return program, args, false
	}
	if base == "env" {
		args = splitEnvString(args)
	}
	i, operands := 0, wrapper.operands
	for i < len(args) {
		arg := args[i]
		switch {
		case arg == "--":
			i++
			// What follows is no option, but still an operand first.
			for ; operands > 0 && i < len(args); operands-- {
				i++
			}
			for wrapper.environment && i < len(args) && assignment(args[i]) {
				i++
			}
			if i >= len(args) {
				return program, args, false
			}
			return args[i], args[i+1:], true
		case strings.HasPrefix(arg, "-"):
			if wrapper.values[arg] {
				i++ // the option's value
			}
			i++
		case wrapper.environment && strings.Contains(arg, "="):
			i++
		case operands > 0:
			operands--
			i++
		default:
			return arg, args[i+1:], true
		}
	}
	return program, args, false
}

// splitEnvString puts the words of env's -S string in its place, as env
// does: env -S "rm -rf x" runs rm. The option may close a cluster (-iS)
// or carry its string attached (-Srm, --split-string=rm).
func splitEnvString(args []string) []string {
	for i := 0; i < len(args); i++ {
		arg, text, next := args[i], "", i+1
		switch {
		case !strings.HasPrefix(arg, "-") && !strings.Contains(arg, "="), arg == "--":
			return args
		case arg == "-u" || arg == "-C" || arg == "--unset" || arg == "--chdir":
			i++ // the option's value
			continue
		case strings.HasPrefix(arg, "--split-string="):
			text = strings.TrimPrefix(arg, "--split-string=")
		case arg == "--split-string" && next < len(args):
			text, next = args[next], next+1
		case !strings.HasPrefix(arg, "--") && strings.HasPrefix(arg, "-") && strings.ContainsRune(arg, 'S') && !strings.ContainsAny(arg[:strings.IndexByte(arg, 'S')], "uC"):
			text = arg[strings.IndexByte(arg, 'S')+1:]
			if text == "" && next < len(args) {
				text, next = args[next], next+1
			}
		default:
			continue
		}
		out := append([]string{}, args[:i]...)
		out = append(out, shellWords(text)...)
		return append(out, args[next:]...)
	}
	return args
}

// shellWords splits a string into words as a shell does, quotes and
// backslashes removed; it expands nothing.
func shellWords(text string) []string {
	var words []string
	var word strings.Builder
	quote, open, escaped := rune(0), false, false
	for _, r := range text {
		switch {
		case escaped:
			word.WriteRune(r)
			escaped = false
		case r == '\\' && quote != '\'':
			escaped, open = true, true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				word.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote, open = r, true
		case r == ' ' || r == '\t' || r == '\n':
			if open {
				words = append(words, word.String())
				word.Reset()
				open = false
			}
		default:
			word.WriteRune(r)
			open = true
		}
	}
	if open {
		words = append(words, word.String())
	}
	return words
}

// remoteValues are ssh's options with a value.
var remoteValues = options("-B", "-b", "-c", "-D", "-E", "-e", "-F", "-I", "-i", "-J", "-L", "-l", "-m", "-O", "-o", "-P", "-p", "-Q", "-R", "-S", "-W", "-w")

// commandString is the text a program hands to a shell, "" for none: su
// and script take it with -c, flock may, watch and ssh join their words.
func commandString(base string, args []string) string {
	switch base {
	case "su", "runuser", "script", "flock":
		for i, arg := range args {
			if (commandFlag(arg) || arg == "--command") && i+1 < len(args) {
				return args[i+1]
			}
			if strings.HasPrefix(arg, "--command=") {
				return strings.TrimPrefix(arg, "--command=")
			}
		}
	case "watch":
		return strings.Join(afterOptions(args, options("-n", "--interval", "-q", "--equexit")), " ")
	case "parallel":
		words := afterOptions(args, options("-j", "--jobs", "-a", "--arg-file", "--colsep", "-I", "--delay", "--timeout"))
		for i, word := range words {
			if strings.HasPrefix(word, ":::") {
				// Its inputs stand for the paths of the command.
				return strings.Join(append(append([]string{}, words[:i]...), words[i+1:]...), " ")
			}
		}
		return strings.Join(words, " ")
	case "ssh":
		if words := afterOptions(args, remoteValues); len(words) > 1 {
			// It starts in the other machine's home, not in the workspace.
			return "cd ~; " + strings.Join(words[1:], " ")
		}
	}
	return ""
}

// afterOptions are the words from the first operand on.
func afterOptions(args []string, values map[string]bool) []string {
	for i := 0; i < len(args); i++ {
		switch arg := args[i]; {
		case arg == "--":
			return args[i+1:]
		case values[arg]:
			i++
		case !strings.HasPrefix(arg, "-"):
			return args[i:]
		}
	}
	return nil
}
