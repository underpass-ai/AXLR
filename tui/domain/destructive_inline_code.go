package domain

import (
	"regexp"
	"strings"
)

// Inline code of an interpreter (python3 -c, perl -e, node -e, a heredoc or
// stdin) was not read by the destructive list: under autonomy `rm -rf ~/x`
// asked and python3 -c "import shutil; shutil.rmtree('/home/me/x')" ran
// without a card (issue #273). It asks now when the code both deletes or
// moves files and names a path outside the workspace. Either alone does not:
// bots call programs by their absolute path from inline code, and code
// cleans up its own files. It reads text, not the language: a path built
// from pieces, a file only overwritten and a script the model wrote and
// then runs pass. The boundary for those is the exec sandbox.

// codeInterpreters run code given in their arguments or on stdin.
var codeInterpreters = map[string]bool{"python": true, "pypy": true, "perl": true, "ruby": true, "node": true, "nodejs": true, "deno": true, "bun": true, "php": true, "lua": true, "luajit": true, "rscript": true, "julia": true}

var (
	// codeFlag is an option that brings code: -c, -e, -E, -r, -p and the
	// clusters that end in one with the code attached or not (-lane,
	// -c'import os'), --eval and --print.
	codeFlag = regexp.MustCompile(`^(?:-[A-Za-z]*[ceErp]|--eval|--print)`)
	// codeRemoves is a call that deletes or moves files, by the names the
	// interpreters' own libraries give it, or a shell remover handed over
	// as a string: os.system("rm …"), run(["rm", …]), `rm …`.
	codeRemoves = regexp.MustCompile(`\b(?:rmtree|remove_tree|removedirs|rimraf)\b` +
		`|\b(?:unlink|rmdir)(?:Sync)?\b` +
		`|\brm(?:Sync)?\s*\(` +
		`|\bos\.(?:remove|renames?|replace|truncate)\b` +
		`|(?:^|[^.\w])remove\s*\(` +
		`|\bshutil\.move\b` +
		`|\brename(?:Sync)?\s*\(?\s*\\?["'$]` +
		`|\bFileUtils\.(?:rm|remove|mv|move)` +
		`|\b(?:File|Dir)\.(?:delete|rename)\b` +
		"|[\"'`]\\s*(?:sudo\\s+)?(?:/(?:usr/)?bin/)?(?:rm|shred|mv)(?:\\s|\\\\?[\"'])")
	// codePath is a path in code: after a quote, or a bare word among the
	// arguments the code reads. A lone or doubled slash outside quotes is a
	// division or a comment. A Windows path counts by its drive.
	codePath = regexp.MustCompile("[\"'`]((?:/|~|\\.\\./|\\$HOME|\\$\\{HOME\\})[^\"'`\\\\\\s]*|\\.\\.\\\\?[\"'`]|[A-Za-z]:[/\\\\][^\"'`\\s]*)" +
		`|(?:^|\s)((?:/[\w.]|~/|\.\./|\$HOME|\$\{HOME\})[^"'\s;,)]*)`)
	// codeHome is the home directory asked of the language.
	codeHome = regexp.MustCompile(`\bexpanduser\b|\bPath\.home\b|\bhomedir\s*\(|\bDir\.home\b|\b(?:ENV|environ|getenv|env)\b[^\w]{1,3}HOME\b`)
)

// interpreter reports a word that names one, versions included (python3.12).
func interpreter(word string) bool {
	return inTable(codeInterpreters, cleanWord(word))
}

// takesCode reports whether an interpreter with these words after it runs
// code the command itself holds: a code option, "-", a heredoc, or no
// operand at all, when its code comes through a pipe or stdin. One that runs
// a file does not.
func takesCode(words []string) bool {
	for _, word := range words {
		switch word = strings.TrimLeft(word, `"'`); {
		case word == "eval" || word == "-" || strings.HasPrefix(word, "<<") || codeFlag.MatchString(word):
			return true
		case word == "|" || word == ";" || word == "&&" || word == "||":
			return true
		case !strings.HasPrefix(word, "-"):
			return false
		}
	}
	return true
}

// codeRemovesOutside judges the text of an interpreter's code, with the
// arguments it is given.
func (j *scriptJudge) codeRemovesOutside(code string) bool {
	if !codeRemoves.MatchString(code) {
		return false
	}
	if codeHome.MatchString(code) {
		return true
	}
	for _, match := range codePath.FindAllStringSubmatch(code, -1) {
		if path := strings.TrimRight(match[1]+match[2], "\"'`\\"); j.outside(path) {
			return true
		}
	}
	return false
}

// inlineCodeRemoves judges a call that runs an interpreter, behind a
// wrapper the judge does not know too (timeout 60 python3 -c …).
func (j *scriptJudge) inlineCodeRemoves(program string, args []string, stdin string) bool {
	words := append([]string{program}, args...)
	for i, word := range words {
		if interpreter(word) {
			return takesCode(words[i+1:]) && j.codeRemovesOutside(strings.Join(words[i+1:], "\n")+"\n"+stdin)
		}
	}
	return false
}

// scriptCodeRemoves judges a shell string that hands code to an
// interpreter. The whole string is read as the code: splitting it at ; or a
// newline, as its commands are, would split the code too.
func (j *scriptJudge) scriptCodeRemoves(script string) bool {
	words := strings.Fields(script)
	for i, word := range words {
		if interpreter(word) && takesCode(words[i+1:]) {
			return j.codeRemovesOutside(script)
		}
	}
	return false
}
