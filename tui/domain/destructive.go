package domain

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// The destructive list (decision K5a of the lifecycle integration design):
// what keeps an approval card under full autonomy. AXLR maintains the list
// in settings (approvals.always_ask names the rules in force) and applies
// it to local_exec by program and arguments.

// Destructive rule names, as settings list them.
const (
	RuleDeleteOutside   = "delete-outside-workspace"
	RuleGitPush         = "git-push"
	RuleGitResetHard    = "git-reset-hard"
	RuleGitClean        = "git-clean"
	RuleGitBranchDelete = "git-branch-delete"
	RuleGitRebase       = "git-rebase"
	RuleNetworkWrite    = "network-write"
)

// DestructiveRules lists every rule, in force by default.
func DestructiveRules() []string {
	return []string{RuleDeleteOutside, RuleGitPush, RuleGitResetHard, RuleGitClean, RuleGitBranchDelete, RuleGitRebase, RuleNetworkWrite}
}

// deleters are programs whose path arguments remove or overwrite.
var deleters = map[string]bool{"rm": true, "rmdir": true, "unlink": true, "shred": true, "mv": true, "cp": true, "dd": true, "truncate": true, "chmod": true, "chown": true}

// fileRemovers delete, move or cut files whatever path they name.
var fileRemovers = map[string]bool{"rm": true, "rmdir": true, "unlink": true, "shred": true, "mv": true, "truncate": true}

// RemovesFiles reports a command that deletes, moves or truncates files,
// behind sudo, env or nice too, with at least one argument that is not a
// flag. It is no rule: the console warns on the command's card, since
// undo restores only what the session's writes and edits changed. On
// 14 October 2026 glm-5.3-flash deleted calc/calc.go "to test path
// resolution" and its card read like any command.
func RemovesFiles(program string, args []string) bool {
	program, args = unwrapPrivilege(program, args)
	if !fileRemovers[filepath.Base(program)] {
		return false
	}
	for _, arg := range args {
		if arg != "" && !strings.HasPrefix(arg, "-") {
			return true
		}
	}
	return false
}

// shells run a command string; their string is matched literally.
var shells = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true, "fish": true, "ksh": true}

// networkWriters are programs whose named subcommands or flags have an
// effect beyond this machine.
var networkWriters = map[string][]string{
	"gh":        {"pr create", "pr merge", "pr close", "release", "repo create", "repo delete", "api -X POST", "api -X PUT", "api -X DELETE", "api -X PATCH", "api --method"},
	"npm":       {"publish", "unpublish", "deprecate"},
	"cargo":     {"publish", "yank"},
	"twine":     {"upload"},
	"docker":    {"push"},
	"kubectl":   {"apply", "delete", "scale"},
	"helm":      {"install", "upgrade", "uninstall", "rollback"},
	"terraform": {"apply", "destroy"},
	"flyctl":    {"deploy"},
	"fly":       {"deploy"},
	"vercel":    {"deploy", "--prod"},
	"aws":       {"deploy", "s3 rm", "s3 sync", "s3 cp"},
	"gcloud":    {"deploy", "delete"},
}

// DestructiveReason names the rule a command falls under, or "" when none
// of the enabled rules does. program and args are the call's; cwd is the
// workspace-relative directory it runs in; enabled names the rules in
// force (nil: every rule).
func DestructiveReason(workspace Workspace, program string, args []string, cwd string, enabled []string) string {
	return DestructiveReasonIn(workspace, false, program, args, cwd, enabled)
}

// DestructiveReasonIn is DestructiveReason for a command whose /tmp is its
// own (privateTmp: the exec sandbox, or an execution's), where deleting a
// plain path under /tmp removes nothing outside the command.
func DestructiveReasonIn(workspace Workspace, privateTmp bool, program string, args []string, cwd string, enabled []string) string {
	return DestructiveReasonOf(workspace, privateTmp, program, args, "", cwd, enabled)
}

// DestructiveReasonOf is DestructiveReasonIn for a command with its stdin:
// a shell that reads its script from stdin (no script file, or -s) is
// judged on that script as on a -c string. Until 30 November 2026 the
// stdin was not read, and {"program":"bash","stdin":"rm -rf ~/x"} ran
// without a card under autonomy (issue #273).
func DestructiveReasonOf(workspace Workspace, privateTmp bool, program string, args []string, stdin, cwd string, enabled []string) string {
	rules := map[string]bool{}
	if enabled == nil {
		enabled = DestructiveRules()
	}
	for _, rule := range enabled {
		rules[rule] = true
	}
	j := scriptJudge{workspace: workspace, rules: rules, cwd: cwd, paths: args, privateTmp: privateTmp}
	if dir := wrapperDirectory(program, args); dir != "" {
		// env -C DIR and sudo -D DIR run the command there, a shell too.
		j.chdir([]string{dir})
	}
	// flock f -c "…" is read before its wrapper is taken off, and su behind
	// sudo after.
	for wrapped := true; wrapped; program, args, wrapped = unwrapOnce(program, args) {
		if script := commandString(filepath.Base(program), args); script != "" {
			// What ssh runs is on another machine: its /tmp is no scratch
			// of this command.
			private := privateTmp && filepath.Base(program) != "ssh"
			if rule := destructiveScript(workspace, script, j.cwd, rules, private); rule != "" {
				return rule
			}
		}
	}
	base := filepath.Base(program)
	if shells[base] {
		script := shellScript(args)
		if script == "" && stdin != "" && readsScriptFromStdin(args) {
			script = stdin
		}
		if script != "" {
			return destructiveScript(workspace, script, j.cwd, rules, privateTmp)
		}
	}
	if base == "xargs" {
		// Its paths come on stdin: {"program":"xargs","args":["rm"],
		// "stdin":"/home/me/x"} ran without a card until 25 December 2026.
		j.paths = append(append([]string{}, args...), strings.Fields(stdin)...)
	}
	if rule := j.command(program, args); rule != "" {
		return rule
	}
	if rule := j.runByUnknown(base, args); rule != "" {
		return rule
	}
	if rules[RuleDeleteOutside] && j.inlineCodeRemoves(program, args, stdin) {
		return RuleDeleteOutside
	}
	return ""
}

// shellScript is the -c string of a shell call, "" when it runs a file.
// Any cluster of short flags with c in it counts: sh -xc and bash -euc run
// their string as -c does.
func shellScript(args []string) string {
	for i, arg := range args {
		if commandFlag(arg) && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

// readsScriptFromStdin reports a shell call that takes its script from
// stdin: -s among its flags, or no operand but "-" (an operand is the
// script file, and its stdin only the script's data). -o and +o take the
// next word as their value.
func readsScriptFromStdin(args []string) bool {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-" || arg == "--":
			continue
		case arg == "-o" || arg == "+o" || arg == "-O" || arg == "+O" || arg == "--rcfile" || arg == "--init-file":
			i++
		case len(arg) > 1 && (arg[0] == '-' || arg[0] == '+') && arg[1] != '-':
			if strings.ContainsRune(arg[1:], 's') {
				return true
			}
		case strings.HasPrefix(arg, "--"):
		default:
			return false
		}
	}
	return true
}

// commandFlag reports a cluster of short shell flags that holds -c.
func commandFlag(arg string) bool {
	if len(arg) < 2 || arg[0] != '-' || arg[1] == '-' {
		return false
	}
	for _, r := range arg[1:] {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') {
			return false
		}
	}
	return strings.ContainsRune(arg[1:], 'c')
}

// discardRedirect is an output redirection to a device that keeps nothing:
// >/dev/null, 2> /dev/null, &>/dev/null, >>/dev/null, >/dev/stderr and the
// like.
var discardRedirect = regexp.MustCompile(`(?:[0-9]*|&)>>?\s*/dev/(?:null|stdout|stderr|tty|fd/[0-9]+)(?:[\s;|&)]|$)`)

// scratchRedirect is an output redirection into /tmp or /var/tmp by a plain
// path: letters, digits and . _ - + @ % , = : / only, ended by a blank, a
// separator or the end. A path with $, a backquote or a quote may hide a
// command substitution, and one with a ".." segment may climb out
// (scratchPath): both keep their card (21 November 2026).
var scratchRedirect = regexp.MustCompile(`(?:[0-9]*|&)>>?\s*(/(?:var/)?tmp/[A-Za-z0-9._+@%,=:/-]*)(?:[\s;|&)]|$)`)

// scratchPath reports a /tmp path that stays in /tmp: no ".." segment.
func scratchPath(path string) bool {
	for _, segment := range strings.Split(path, "/") {
		if segment == ".." {
			return false
		}
	}
	return true
}

// withoutScratchRedirects is script with its redirections into /tmp by a
// plain path that stays there replaced by a blank, keeping the separator
// that ended each.
func withoutScratchRedirects(script string) string {
	return scratchRedirect.ReplaceAllStringFunc(script, func(match string) string {
		parts := scratchRedirect.FindStringSubmatch(match)
		if !scratchPath(parts[1]) {
			return match
		}
		end := match[strings.Index(match, parts[1])+len(parts[1]):]
		return " " + end
	})
}

// destructiveScript matches a shell string literally: a card for a false
// positive costs a keypress, a missed deletion costs more.
func destructiveScript(workspace Workspace, script, cwd string, rules map[string]bool, privateTmp bool) string {
	// A redirection to a discard device writes nothing: "2>/dev/null" held
	// the ">/" of an overwrite outside the workspace and put a card on every
	// probe a local model wrote (13 of 13 cards on wrx80, 20 November 2026).
	script = discardRedirect.ReplaceAllString(script, " ")
	// Nor does one into the temporary directory, scratch space by design
	// and private to the command under the exec sandbox: a local model
	// checking a draft with printf … > /tmp/x raised six cards in one plan
	// (wrx80, 20 November 2026). Deleting there keeps its card.
	script = withoutScratchRedirects(script)
	// Blanks are folded so that a stripped redirection between a rule's
	// words, as in "git 2>/dev/null push", does not split them.
	lower := " " + strings.ToLower(strings.Join(strings.Fields(script), " ")) + " "
	for _, rule := range []struct{ name, pattern string }{{RuleGitPush, "git push"}, {RuleGitResetHard, "reset --hard"}, {RuleGitClean, "git clean"}, {RuleGitBranchDelete, "branch -d"}, {RuleGitBranchDelete, "branch --delete"}, {RuleGitRebase, "git rebase"}} {
		if rules[rule.name] && strings.Contains(lower, rule.pattern) {
			return rule.name
		}
	}
	if rules[RuleNetworkWrite] {
		for _, pattern := range []string{"curl -x post", "curl -x put", "curl -x delete", "curl -x patch", "--data", "-d '", "-d \"", "--upload-file", "wget --post", "gh pr create", "gh pr merge", "gh release", "npm publish", "cargo publish", "docker push", "kubectl apply", "kubectl delete", "terraform apply", "terraform destroy", "helm install", "helm upgrade"} {
			if strings.Contains(lower, pattern) {
				return RuleNetworkWrite
			}
		}
	}
	return destructiveCommands(workspace, script, cwd, rules, privateTmp)
}

// gitValues are git's own options that take the next word as their value.
var gitValues = options("-C", "-c", "--git-dir", "--work-tree", "--namespace", "--attr-source", "--config-env", "--super-prefix")

// gitCommand is the subcommand of a git call and its arguments, an alias
// the call itself defines (-c alias.p=push) expanded; script is the shell
// text of an alias that starts with "!".
func gitCommand(args []string) (sub string, rest []string, script string) {
	aliases := map[string]string{}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case gitValues[arg]:
			i++ // the option's value
			if arg == "-c" && i < len(args) {
				if name, value, set := strings.Cut(args[i], "="); set && strings.HasPrefix(strings.ToLower(name), "alias.") {
					aliases[name[len("alias."):]] = value
				}
			}
		case !strings.HasPrefix(arg, "-"):
			sub, rest = arg, args[i+1:]
			if value, aliased := aliases[sub]; aliased {
				if strings.HasPrefix(value, "!") {
					return sub, rest, value[1:]
				}
				if words := shellWords(value); len(words) > 0 {
					sub, rest = words[0], append(append([]string{}, words[1:]...), rest...)
				}
			}
			return sub, rest, ""
		}
	}
	return "", nil, ""
}

// gitRule names the git rule a call falls under.
func gitRule(base string, args []string) string {
	if base != "git" {
		return ""
	}
	sub, rest, _ := gitCommand(args)
	switch sub {
	case "push", "send-pack":
		return RuleGitPush
	case "subtree", "lfs":
		if len(rest) > 0 && slices.Contains(rest, "push") {
			return RuleGitPush
		}
	case "reset":
		for _, arg := range rest {
			if longOption(arg, "--hard", 4) {
				return RuleGitResetHard
			}
		}
	case "clean":
		return RuleGitClean
	case "branch":
		for _, arg := range rest {
			if longOption(arg, "--delete", 3) || deletesBranch(arg) {
				return RuleGitBranchDelete
			}
		}
	case "rebase":
		return RuleGitRebase
	}
	return ""
}

// longOption reports an option written whole or shortened to at least
// size letters, dashes included, as git accepts it: --del is --delete.
func longOption(arg, name string, size int) bool {
	return len(arg) >= size && strings.HasPrefix(name, arg)
}

// deletesBranch reports a cluster of git branch's short flags that holds
// -d or -D: -fd deletes as -D does. -u and -t take what follows them.
func deletesBranch(arg string) bool {
	if len(arg) < 2 || arg[0] != '-' || arg[1] == '-' {
		return false
	}
	for _, flag := range arg[1:] {
		switch flag {
		case 'd', 'D':
			return true
		case 'u', 't':
			return false
		}
	}
	return false
}

// curlValues are curl's short options that take a value, attached or as
// the next word.
const curlValues = "AbcCdDeEFhHKmoPQrtTuUwxXyYz"

// curlWrite reports a curl that sends a body or uses a method other than
// GET and HEAD. Its short options cluster and carry their value attached:
// -sXPOST and -d@file ran without a card until 25 December 2026.
func curlWrite(args []string) bool {
	reads := func(method string) bool {
		method = strings.ToUpper(strings.TrimPrefix(method, "="))
		return method == "GET" || method == "HEAD"
	}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--request":
			if i+1 < len(args) && !reads(args[i+1]) {
				return true
			}
			i++
		case strings.HasPrefix(arg, "--request="):
			if !reads(strings.TrimPrefix(arg, "--request")) {
				return true
			}
		case strings.HasPrefix(arg, "--data"), strings.HasPrefix(arg, "--form"), strings.HasPrefix(arg, "--upload-file"), strings.HasPrefix(arg, "--json"):
			return true
		case strings.HasPrefix(arg, "--") || !strings.HasPrefix(arg, "-"):
		default:
			for at, flag := range arg[1:] {
				if !strings.ContainsRune(curlValues, flag) {
					continue
				}
				if flag == 'd' || flag == 'F' || flag == 'T' {
					return true
				}
				value := arg[at+2:]
				if value == "" {
					i++
					if i < len(args) {
						value = args[i]
					}
				}
				if flag == 'X' && value != "" && !reads(value) {
					return true
				}
				break
			}
		}
	}
	return false
}

// ghAPIWrite reports a `gh api` that changes something: a method other
// than GET, or fields without one, which gh sends as a POST. A GraphQL
// query is always a POST; only a mutation writes.
func ghAPIWrite(args []string) bool {
	if len(args) == 0 || args[0] != "api" {
		return false
	}
	method, fields, graphql, mutation := "", false, false, false
	for i := 1; i < len(args); i++ {
		arg := args[i]
		switch {
		case (arg == "-X" || arg == "--method") && i+1 < len(args):
			i++
			method = args[i]
		case strings.HasPrefix(arg, "--method="):
			method = strings.TrimPrefix(arg, "--method=")
		case strings.HasPrefix(arg, "-X"):
			method = strings.TrimPrefix(arg[2:], "=")
		case strings.HasPrefix(arg, "-f"), strings.HasPrefix(arg, "-F"), strings.HasPrefix(arg, "--field"), strings.HasPrefix(arg, "--raw-field"), strings.HasPrefix(arg, "--input"):
			fields = true
		case arg == "graphql":
			graphql = true
		}
		mutation = mutation || strings.Contains(arg, "mutation") || strings.HasPrefix(arg, "--input") || strings.Contains(arg, "query=@")
	}
	switch method = strings.ToUpper(method); {
	case graphql:
		return mutation
	case method == "":
		return fields
	}
	return method != "GET" && method != "HEAD"
}

// networkWrite reports a network call with effect.
func networkWrite(base string, args []string, words string) bool {
	switch base {
	case "curl":
		if curlWrite(args) {
			return true
		}
	case "gh":
		if ghAPIWrite(args) {
			return true
		}
	case "kubectl":
		if kubectlRolloutWrite(args) {
			return true
		}
	case "wget":
		for _, arg := range args {
			if strings.HasPrefix(arg, "--post-") || strings.HasPrefix(arg, "--body-") || strings.HasPrefix(arg, "--method=") && !strings.HasSuffix(strings.ToUpper(arg), "=GET") || arg == "--method" {
				return true
			}
		}
	}
	for _, pattern := range networkWriters[base] {
		if strings.Contains(" "+words+" ", " "+pattern+" ") || strings.HasPrefix(words, base+" "+pattern) {
			return true
		}
	}
	return false
}

// kubectlRolloutReads are the rollout subcommands that only read: on
// 31 October 2026 a read-only SRE bot's `kubectl rollout history` waited
// for a decision nobody gave, although its rules allowed the call, and
// expired at its deadline.
var kubectlRolloutReads = map[string]bool{"status": true, "history": true}

// kubectlRolloutWrite reports a `kubectl rollout` that changes the
// cluster (undo, restart, pause, resume). Only a read subcommand written
// right after rollout is a read; anything else, flags between them
// included, counts as a write.
func kubectlRolloutWrite(args []string) bool {
	for i, arg := range args {
		if arg == "rollout" {
			return i+1 >= len(args) || !kubectlRolloutReads[args[i+1]]
		}
	}
	return false
}

// outsideWorkspace reports a path that resolves outside the workspace
// root: absolute elsewhere, under the home directory, or climbing out.
func outsideWorkspace(workspace Workspace, cwd, path string) bool {
	root := filepath.Clean(string(workspace))
	if root == "." || root == "" {
		return false
	}
	if strings.HasPrefix(path, "~") {
		return true
	}
	// Commands are POSIX shell words: a leading slash is absolute on every
	// platform (on Windows filepath.IsAbs says otherwise, seen in CI on
	// 13 October 2026).
	if !filepath.IsAbs(path) && !strings.HasPrefix(path, "/") {
		path = filepath.Join(root, cwd, path)
	}
	path = filepath.Clean(path)
	return path != root && !strings.HasPrefix(path, root+string(filepath.Separator))
}
