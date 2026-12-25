package domain

import (
	"errors"
	"fmt"
	"strings"
)

// PrefixRule is one rule of a policy's local_exec.require_prefix: the
// program may run only right behind the prefix's words, as in
// `flock /path/to/lock cargo …`. The words are matched exactly as the
// command spells them once its quotes are taken off: the policy says how
// the wrapper is written, "/usr/bin/flock" or "flock -n" are other
// commands. The program is matched by its base name and without case,
// so "/usr/bin/cargo", "cargo.exe" and "CARGO" are cargo.
//
// Added on 19 December 2026 (issue #317): told in the prompt to run
// cargo only as `flock <lock> cargo …`, a local model ran it without the
// wrapper 6 times in 52 commands, and a deny rule could not say "only
// behind this".
type PrefixRule struct {
	Program string
	Prefix  []string
}

const (
	maxPrefixWords   = 16
	maxPrefixRules   = 32
	maxPrefixProgram = 128
	maxPrefixWord    = 256
)

func NewPrefixRule(program string, prefix []string) (PrefixRule, error) {
	rule := PrefixRule{Program: program, Prefix: append([]string(nil), prefix...)}
	return rule, rule.Validate()
}

func (r PrefixRule) Validate() error {
	if r.Program == "" || len(r.Program) > maxPrefixProgram || r.Program[0] == '-' || r.Program[0] == '.' {
		return errors.New("a require_prefix rule names a program, at most 128 characters")
	}
	for _, c := range r.Program {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("._+-", c)) {
			return fmt.Errorf("require_prefix %q: the program is a bare name of letters, digits and . _ + -, matched by base name wherever it runs from", r.Program)
		}
	}
	if len(r.Prefix) == 0 || len(r.Prefix) > maxPrefixWords {
		return fmt.Errorf("require_prefix %q: the prefix is 1 to 16 words", r.Program)
	}
	for _, word := range r.Prefix {
		if word == "" || len(word) > maxPrefixWord || !printable(word) {
			return fmt.Errorf("require_prefix %q: each word of the prefix is 1 to 256 printable characters", r.Program)
		}
		if namesProgram(word, r.Program) {
			// The program would have to follow itself: no command could
			// ever satisfy the rule.
			return fmt.Errorf("require_prefix %q: the prefix may not name the program", r.Program)
		}
	}
	return nil
}

func (r PrefixRule) clone() PrefixRule {
	return PrefixRule{Program: r.Program, Prefix: append([]string(nil), r.Prefix...)}
}

// Form is the command line the rule requires, as the model reads it:
// `flock /path/to/lock cargo …`.
func (r PrefixRule) Form() string {
	words := make([]string, 0, len(r.Prefix)+2)
	for _, word := range r.Prefix {
		words = append(words, quoteWord(word))
	}
	return strings.Join(append(words, r.Program, "…"), " ")
}

// precedes reports the rule's prefix as the words right before words[at].
func (r PrefixRule) precedes(words []string, at int) bool {
	if at < len(r.Prefix) {
		return false
	}
	for i, word := range r.Prefix {
		if words[at-len(r.Prefix)+i] != word {
			return false
		}
	}
	return true
}

func validPrefixRules(rules []PrefixRule) error {
	if len(rules) == 0 || len(rules) > maxPrefixRules {
		return errors.New("local_exec.require_prefix holds 1 to 32 rules")
	}
	for i, rule := range rules {
		if err := rule.Validate(); err != nil {
			return err
		}
		for _, earlier := range rules[:i] {
			if strings.EqualFold(earlier.Program, rule.Program) {
				return fmt.Errorf("require_prefix %q: one rule per program", rule.Program)
			}
		}
	}
	return nil
}

func clonePrefixRules(rules []PrefixRule) []PrefixRule {
	if rules == nil {
		return nil
	}
	out := make([]PrefixRule, 0, len(rules))
	for _, rule := range rules {
		out = append(out, rule.clone())
	}
	return out
}

// namesProgram reports a command word that runs program: its base name,
// past a / or a \, without case and without .exe; zsh's =cargo, which
// expands to cargo's path, too.
func namesProgram(word, program string) bool {
	word = strings.TrimLeft(word, "=")
	base := word[strings.LastIndexAny(word, `/\`)+1:]
	if len(base) > 4 && strings.EqualFold(base[len(base)-4:], ".exe") {
		base = base[:len(base)-4]
	}
	return strings.EqualFold(base, program)
}

// quoteWord writes a word as sh reads it back: as it is when it holds
// nothing the shell would take apart, single-quoted otherwise.
func quoteWord(word string) string {
	plain := word != ""
	for _, c := range word {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("._+-/=:,@%", c)) {
			plain = false
			break
		}
	}
	if plain {
		return word
	}
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}
