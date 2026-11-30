package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// HostRememberName records one memory in KMP in one call; see RememberTool.
const HostRememberName root.ToolName = "axlr_remember"

// Recording one memory and one relation took 18 model requests on 8
// October 2026: kmp_guide, kmp_inspect five times (23.6 KB of results), and
// kmp_write_memory four times, each answered needs_review, besides 7.4 KB of
// schema reads kept in the history. axlr_remember takes what the model
// knows and does the rest in the console. evidence is one string, an item
// per line: on 10 October 2026 claude-haiku-5.5's first call wrote the
// array as repeated "evidence" keys with bare text, twice out of two, and
// each write cost an extra request. An array is still accepted.
var rememberSchema = `{"type":"object","properties":{` +
	`"kind":{"type":"string","enum":["` + strings.Join(rememberKinds, `","`) + `"]},` +
	`"text":{"type":"string","minLength":1,"maxLength":4000},` +
	`"summary_en":{"type":"string","minLength":1,"maxLength":4000,"description":"Required with every text: text rendered in plain English, keeping identifiers, paths, commands and code verbatim (text itself when it is already English). A strict store refuses a memory in another language without it."},` +
	`"evidence":{"type":"string","minLength":1,"maxLength":8200,"description":"One to eight evidence items, one per line (a file:line and what it shows, a command and its result); each line at most 1000 characters."},` +
	`"links":{"type":"array","maxItems":8,"items":{"type":"object","properties":{"ref":{"type":"string","minLength":1},"rel":{"type":"string","minLength":1},"why":{"type":"string","minLength":1,"maxLength":1000},"evidence":{"type":"string","maxLength":1000}},"required":["ref","rel","why"],"additionalProperties":false}},` +
	`"about":{"type":"string","minLength":1,"maxLength":256},` +
	`"continuation":{"type":"string","minLength":1,"maxLength":256,"description":"Only to commit a write that came back needs_review, sent alone; leave it out otherwise."}},"additionalProperties":false}`

// rememberKinds are the memory kinds kmp_write_memory accepts. The console
// checks a kind before calling KMP: on 14 October 2026 glm-5.3-flash sent
// "fix" despite the schema's enum, and KMP's refusal ("invalid
// kmp_write_memory kind") did not say which kinds it takes.
var rememberKinds = []string{"decision", "constraint", "observation", "feedback", "preference", "error_path", "success_path", "semantic_delta", "derived_value"}

// RememberTool is axlr_remember, offered while the model records memory
// itself: KMP has kmp_write_memory and no ceremony or mode refuses it.
// summary_en is asked for with every text: on 14 October 2026 every
// axlr_remember of a Spanish session came without it, a strict store
// refused each one and the model retried. The schema cannot require it,
// since a continuation is sent alone.
func RememberTool() domain.AvailableTool {
	identity, _ := domain.NewHostToolIdentity(domain.HostOperationRemember)
	schema, _ := root.NewJSONObject([]byte(rememberSchema))
	return domain.AvailableTool{Identity: identity, Definition: root.ToolDefinition{
		Name:        HostRememberName,
		Description: "Record one durable memory in one call: kind, text, summary_en (always: text in plain English with identifiers kept verbatim, so a strict store never refuses it), its evidence and optional links to refs you saw (rel such as supports, depends_on, supersedes, contradicts, corrects, restates or derived_from, and why). evidence is one string with an item per line. Example: {\"kind\":\"constraint\",\"text\":\"…\",\"evidence\":\"runtime/config.go:37 const HardTimeout = 5 * time.Minute\\ngo test ./runtime/ ok\"}. The console writes it under the session's about (the one session metadata and axlr_session show: the selected about, by default the workspace's project about) unless you name one, labels it with the session and workspace, and derives the idempotency key, so a retry never duplicates it; it needs no registration or schema read. A write with links returns needs_review with the stored context they touch and writes nothing: check it, then call again with only the continuation to commit, or correct the links. Approved like kmp_write_memory.",
		Parameters:  schema,
	}}
}

// offersRemember reports whether a request offers axlr_remember: KMP is
// connected with kmp_write_memory and the model records memory itself.
func (u ContinueTurnUseCase) offersRemember(s domain.Session) bool {
	return u.Remember != nil && modelRecordsMemory(s)
}

// hostRemember turns axlr_remember's arguments into a request: the
// session's about (memoryAbout) unless one is named, labels for the session,
// the workspace and the execution's correlation ids (until 30 November
// 2026 only the first two, issue #268), and a key derived from what is
// recorded.
func (u HostToolUseCase) hostRemember(ctx context.Context, session domain.Session, arguments root.JSONValue) (any, error) {
	if u.Memory == nil {
		return nil, errors.New("memory is not connected in this console")
	}
	if !modelRecordsMemory(session) {
		return nil, errors.New("this session does not record memory itself: the mode or the running ceremony leaves it to the console")
	}
	var args struct {
		About, Kind, Text, Continuation string
		SummaryEN                       string `json:"summary_en"`
		Evidence                        json.RawMessage
		Links                           []struct{ Ref, Rel, Why, Evidence string }
	}
	if err := json.Unmarshal(arguments.Bytes(), &args); err != nil {
		return nil, errors.New("axlr_remember arguments must match its schema")
	}
	// A strict-schema model fills the optional fields it has nothing for
	// with blanks (12 November 2026: continuation " "): a blank about or
	// continuation is one left out.
	args.About, args.Continuation = strings.TrimSpace(args.About), strings.TrimSpace(args.Continuation)
	// A write with no links never comes back needs_review, so it never has
	// a continuation to send: a strict-schema model (Codex, 12 November 2026)
	// fills every field and sent {"kind":…,"text":…,"links":[],
	// "continuation":"write"}, refused each time. Such a write is new, and
	// the filled continuation is left out.
	fresh := args.Kind != "" && strings.TrimSpace(args.Text) != "" && len(args.Links) == 0
	if args.Continuation != "" && !fresh {
		if args.Kind != "" || args.Text != "" || (len(args.Evidence) != 0 && string(args.Evidence) != "null") || len(args.Links) != 0 || args.About != "" {
			return nil, errors.New("send the continuation alone to commit a reviewed write")
		}
		return u.Memory.Remember(ctx, RememberRequest{Continuation: args.Continuation})
	}
	if args.Kind == "" || strings.TrimSpace(args.Text) == "" || len(args.Evidence) == 0 {
		return nil, errors.New("axlr_remember needs kind, text and at least one evidence item, or a continuation")
	}
	if !slices.Contains(rememberKinds, args.Kind) {
		return nil, fmt.Errorf("axlr_remember kind %q is not one KMP takes: use one of %s", args.Kind, strings.Join(rememberKinds, ", "))
	}
	evidence, err := rememberEvidence(args.Evidence)
	if err != nil {
		return nil, err
	}
	// A strict-schema model (Codex gpt-6.1-sol, 12 and 13 November 2026)
	// often opens with a filler call, {"text":"x","evidence":"x",
	// "summary_en":"x"}, before the real one; KMP accepted it and the team's
	// store kept a memory that says nothing. Evidence that only repeats the
	// text shows nothing, so the call is refused and nothing is written.
	if len(evidence) == 1 && evidence[0] == strings.TrimSpace(args.Text) {
		return nil, fmt.Errorf("axlr_remember evidence only repeats the text %q: nothing was written; send the memory with what shows it (a file:line, a command and its result)", truncateRunes(evidence[0], 60))
	}
	state := session.Export()
	about := args.About
	if about == "" {
		var err error
		if about, err = sessionMemoryAbout(ctx, u.Labels, state); err != nil {
			return nil, err
		}
	} else if err := checkRememberAbout(session, about); err != nil {
		return nil, err
	}
	request := RememberRequest{About: about, Kind: args.Kind, Text: args.Text, SummaryEN: strings.TrimSpace(args.SummaryEN), Evidence: evidence,
		Labels: labelCorrelation(map[string][]string{"session": {string(state.ID)}, "ws": {string(state.Workspace)}}, session)}
	for _, link := range args.Links {
		request.Links = append(request.Links, MemoryLink{Ref: link.Ref, Rel: link.Rel, Why: link.Why, Evidence: link.Evidence})
	}
	sum := sha256.Sum256([]byte(about + "\x00" + args.Kind + "\x00" + args.Text))
	request.IdempotencyKey = "axlr:remember:" + hex.EncodeToString(sum[:8])
	return u.Memory.Remember(ctx, request)
}

// rememberEvidenceItems and rememberEvidenceRunes bound axlr_remember's
// evidence after it is split into items.
const (
	rememberEvidenceItems = 8
	rememberEvidenceRunes = 1000
)

// rememberEvidence reads axlr_remember's evidence: a string with an item per
// line, or, as the schema had it before, an array of strings. Items are
// trimmed, empty ones dropped, and one to eight must remain, each at most
// 1000 characters.
func rememberEvidence(raw json.RawMessage) ([]string, error) {
	var lines []string
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		if !strings.Contains(text, "\n") {
			// On 10 October 2026 claude-haiku-5.5 escaped the example's
			// line break once more and sent a backslash and an n.
			text = strings.ReplaceAll(text, `\n`, "\n")
		}
		lines = strings.Split(text, "\n")
	} else if err := json.Unmarshal(raw, &lines); err != nil {
		return nil, errors.New("axlr_remember evidence must be a string with one item per line")
	}
	items := make([]string, 0, len(lines))
	for _, line := range lines {
		if line = strings.TrimSpace(line); line != "" {
			items = append(items, line)
		}
	}
	if len(items) == 0 || len(items) > rememberEvidenceItems {
		return nil, fmt.Errorf("axlr_remember evidence needs one to %d non-empty lines, got %d", rememberEvidenceItems, len(items))
	}
	for i, item := range items {
		if n := utf8.RuneCountInString(item); n > rememberEvidenceRunes {
			return nil, fmt.Errorf("axlr_remember evidence line %d has %d characters, more than %d", i+1, n, rememberEvidenceRunes)
		}
	}
	return items, nil
}

// rememberAccepted reads an axlr_remember result: a host result, not a
// runtime envelope, whose memory KMP accepted.
func rememberAccepted(result string) (about, key string, ok bool) {
	var written struct {
		Accepted       bool   `json:"accepted"`
		About          string `json:"about"`
		IdempotencyKey string `json:"idempotency_key"`
	}
	if json.Unmarshal([]byte(result), &written) != nil || !written.Accepted {
		return "", "", false
	}
	return written.About, written.IdempotencyKey, true
}

// truncateRunes cuts s to at most n runes, for quoting it in an error.
func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}
