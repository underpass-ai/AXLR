package domain

import (
	"strings"
)

// A shell string judged under a require_prefix rule is read by a reader
// of its own, strict where destructive_script.go is lenient: that one
// errs toward a card, a keypress; this one decides whether a command runs
// outside the wrapper, so what it cannot read with confidence it refuses
// (unreadableScript) instead of guessing. It takes the quotes off as sh
// does, so c\argo, ca''rgo and "car"go are cargo, and splits the string
// into simple commands at ; & | ( ) and newlines. Splitting more than the
// shell does is safe: it can only part a prefix from its program, which
// refuses the command.

// scriptWord is one word of a shell string with its quotes taken off.
type scriptWord struct {
	text string
	// glob is the word as a pattern: unquoted * ? [ as they are, quoted
	// ones escaped, and a brace expansion as *.
	glob string
	// expands: an unquoted or double-quoted $name, ${…} or $1, whose
	// value the string does not say.
	expands bool
	// pattern: an unquoted * ? [ or brace expansion, which the shell
	// replaces by the names it matches.
	pattern bool
}

// unreadableScript is a construct the reader does not follow.
type unreadableScript struct{ what string }

func (u unreadableScript) Error() string { return u.what }

// scriptReader walks one shell string.
type scriptReader struct {
	in       []rune
	at       int
	commands [][]scriptWord
	words    []scriptWord
	word     scriptWord
	started  bool // the word has begun, if only with ""
	// target: the next word is a redirection's file, not part of the
	// command.
	target bool
}

// readScript splits a shell string into its simple commands, each the
// words it runs with its redirections' files left out.
func readScript(script string) ([][]scriptWord, error) {
	r := &scriptReader{in: []rune(script)}
	for r.at < len(r.in) {
		if err := r.step(); err != nil {
			return nil, err
		}
	}
	r.endWord()
	if r.target {
		return nil, unreadableScript{"a redirection without its file"}
	}
	r.endCommand()
	return r.commands, nil
}

func (r *scriptReader) peek(offset int) rune {
	if r.at+offset < len(r.in) {
		return r.in[r.at+offset]
	}
	return 0
}

func (r *scriptReader) step() error {
	c := r.in[r.at]
	switch {
	case c == '\\':
		next := r.peek(1)
		r.at += 2
		switch {
		case next == '\n': // a continued line
		case next == 0:
			r.literal('\\', true)
		default:
			r.literal(next, true)
		}
	case c == '\'':
		end := r.at + 1
		for end < len(r.in) && r.in[end] != '\'' {
			end++
		}
		if end >= len(r.in) {
			return unreadableScript{"unbalanced quotes"}
		}
		r.started = true
		for _, q := range r.in[r.at+1 : end] {
			r.literal(q, true)
		}
		r.at = end + 1
	case c == '"':
		return r.doubleQuoted()
	case c == '`':
		return unreadableScript{"command substitution"}
	case c == '$':
		return r.dollar(false)
	case c == ' ' || c == '\t':
		// A carriage return is no blank to sh: flock /l<CR> locks "/l\r".
		r.endWord()
		r.at++
	case c == '\n' || c == ';' || c == '|' || c == ')':
		return r.separate()
	case c == '(':
		if r.functionDefinition() {
			return unreadableScript{"a function definition"}
		}
		return r.separate()
	case c == '&':
		if r.peek(1) == '>' {
			r.endWord()
			r.at++
			return r.redirect()
		}
		return r.separate()
	case c == '<' || c == '>':
		return r.redirect()
	case c == '{':
		return r.brace()
	case c == '[' && !r.closesBracket():
		r.literal(c, false)
		r.at++
	case c == '*' || c == '?' || c == '[':
		r.word.text += string(c)
		r.word.glob += string(c)
		r.word.pattern, r.started = true, true
		r.at++
	default:
		r.literal(c, false)
		r.at++
	}
	return nil
}

// literal adds one character that stands for itself; a quoted one is
// escaped in the word's pattern.
func (r *scriptReader) literal(c rune, quoted bool) {
	r.started = true
	r.word.text += string(c)
	if quoted && strings.ContainsRune(`*?[]\`, c) {
		r.word.glob += `\`
	}
	r.word.glob += string(c)
}

func (r *scriptReader) doubleQuoted() error {
	r.at++
	r.started = true
	for r.at < len(r.in) {
		c := r.in[r.at]
		switch c {
		case '"':
			r.at++
			return nil
		case '`':
			return unreadableScript{"command substitution"}
		case '$':
			if err := r.dollar(true); err != nil {
				return err
			}
			continue
		case '\\':
			next := r.peek(1)
			switch next {
			case '$', '`', '"', '\\':
				r.literal(next, true)
				r.at += 2
				continue
			case '\n':
				r.at += 2
				continue
			}
		}
		r.literal(c, true)
		r.at++
	}
	return unreadableScript{"unbalanced quotes"}
}

// dollar reads an expansion: a name, ${…} or a special parameter whose
// value the string does not say, or a $ that stands for itself.
func (r *scriptReader) dollar(quoted bool) error {
	next := r.peek(1)
	switch {
	case next == '(':
		return unreadableScript{"command substitution"}
	case next == '\'' && !quoted:
		return unreadableScript{"ANSI-C quoting ($'…')"}
	case next == '"' && !quoted:
		return unreadableScript{`a translated string ($"…")`}
	case next == '{':
		end := r.at + 2
		for end < len(r.in) && r.in[end] != '}' {
			if strings.ContainsRune("$`'\"\\", r.in[end]) {
				return unreadableScript{"a nested expansion"}
			}
			end++
		}
		if end >= len(r.in) {
			return unreadableScript{"unbalanced braces"}
		}
		r.expansion(r.in[r.at : end+1])
		r.at = end + 1
	case next >= '0' && next <= '9' || strings.ContainsRune("@*#?-$!", next) && next != 0:
		r.expansion(r.in[r.at : r.at+2])
		r.at += 2
	case next == '_' || next >= 'a' && next <= 'z' || next >= 'A' && next <= 'Z':
		end := r.at + 1
		for end < len(r.in) && (r.in[end] == '_' || r.in[end] >= 'a' && r.in[end] <= 'z' || r.in[end] >= 'A' && r.in[end] <= 'Z' || r.in[end] >= '0' && r.in[end] <= '9') {
			end++
		}
		r.expansion(r.in[r.at:end])
		r.at = end
	default:
		r.literal('$', quoted)
		r.at++
	}
	return nil
}

func (r *scriptReader) expansion(text []rune) {
	r.started = true
	r.word.expands = true
	r.word.text += string(text)
	// Its value may be any name: as a pattern it is *.
	r.word.glob += "*"
}

// functionDefinition reports name() or name (): a function, which could
// stand in for any command the string runs after it, the wrapper too.
func (r *scriptReader) functionDefinition() bool {
	for i := r.at + 1; i < len(r.in); i++ {
		switch r.in[i] {
		case ' ', '\t':
			continue
		case ')':
			return true
		}
		return false
	}
	return false
}

// redirect reads a redirection operator; its file is the next word. A
// here-doc or a here-string feeds the command text the reader does not
// judge, and <( ) or >( ) runs a command in a word.
func (r *scriptReader) redirect() error {
	if r.in[r.at] == '<' && r.peek(1) == '<' {
		return unreadableScript{"a here-doc"}
	}
	if r.peek(1) == '(' {
		return unreadableScript{"process substitution"}
	}
	// A word of digits right before the operator is its descriptor.
	if r.started && !r.word.expands && !r.word.pattern && strings.Trim(r.word.text, "0123456789") == "" {
		r.word, r.started = scriptWord{}, false
	}
	r.endWord()
	r.at++
	for r.at < len(r.in) && strings.ContainsRune("<>&|", r.in[r.at]) {
		if r.in[r.at] == '|' && r.in[r.at-1] != '>' {
			break
		}
		r.at++
	}
	if r.peek(0) == '(' {
		return unreadableScript{"process substitution"}
	}
	r.target = true
	return nil
}

// brace reads a {: a brace expansion when it holds a , or .. before its
// }, which may spell any name; a { or } alone, or {}, stands for itself.
func (r *scriptReader) brace() error {
	end, depth, expands := r.at, 0, false
	for ; end < len(r.in); end++ {
		c := r.in[end]
		if strings.ContainsRune(" \t\n;&|()<>", c) {
			break
		}
		switch c {
		case '{':
			depth++
		case '}':
			depth--
		case ',':
			expands = true
		case '.':
			expands = expands || end+1 < len(r.in) && r.in[end+1] == '.'
		}
		if depth == 0 {
			break
		}
	}
	if !expands || end >= len(r.in) || r.in[end] != '}' {
		r.literal('{', false)
		r.at++
		return nil
	}
	group := r.in[r.at : end+1]
	if strings.ContainsAny(string(group), "$`'\"\\") {
		return unreadableScript{"a brace expansion with quotes or expansions"}
	}
	r.started = true
	r.word.text += string(group)
	r.word.glob += "*"
	r.word.pattern = true
	r.at = end + 1
	return nil
}

// closesBracket reports a [ with its ] later in the word: a bracket
// pattern. A [ alone, as in [ -f x ] or [[ … ]], stands for itself.
func (r *scriptReader) closesBracket() bool {
	for i := r.at + 1; i < len(r.in) && !strings.ContainsRune(" \t\n;&|()<>", r.in[i]); i++ {
		if r.in[i] == ']' {
			return true
		}
	}
	return false
}

// separate ends a command at a separator; a redirection still waiting
// for its file is a string the shell would refuse.
func (r *scriptReader) separate() error {
	r.endWord()
	if r.target {
		return unreadableScript{"a redirection without its file"}
	}
	r.endCommand()
	r.at++
	return nil
}

func (r *scriptReader) endWord() {
	if !r.started {
		return
	}
	if r.target {
		r.target = false
	} else {
		r.words = append(r.words, r.word)
	}
	r.word, r.started = scriptWord{}, false
}

func (r *scriptReader) endCommand() {
	r.endWord()
	if len(r.words) > 0 {
		r.commands = append(r.commands, r.words)
	}
	r.words = nil
}
