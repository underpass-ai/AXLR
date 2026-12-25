package application

import (
	"fmt"
	"strings"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// Bounds of the handoff note: a successor starts small, and the files hold
// the work itself.
const (
	handoffFiles    = 40
	handoffCommands = 20
	handoffSaid     = 2 << 10
)

// turnPrompt is what the person asked in the running turn, without the
// console notes appended to it: the request and, after it, each message
// they sent while it was worked on. Until 25 December 2026 it was the last
// of those messages alone, and a steered run's request was lost at the cap.
func turnPrompt(messages []root.Message) string {
	var parts []string
	for _, index := range turnPrompts(messages) {
		if text := strings.TrimSpace(PersonTyped(string(messages[index].Content))); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n\n")
}

// turnPrompts are the indexes of the running turn's person messages: its
// prompt and the ones steered into it.
func turnPrompts(messages []root.Message) []int {
	var indexes []int
	for i := activeTurnStart(messages); i < len(messages); i++ {
		if messages[i].Role == root.RoleUser && !strings.HasPrefix(string(messages[i].Content), "[AXLR") {
			indexes = append(indexes, i)
		}
	}
	return indexes
}

// turnWorked reports whether anything followed the prompt at start: an
// answer, a call or a result.
func turnWorked(messages []root.Message, start int) bool {
	for _, message := range messages[min(start, len(messages)):] {
		if message.Role == root.RoleAssistant || message.Role == root.RoleTool {
			return true
		}
	}
	return false
}

// Continuations is how many sessions in a row will have continued the
// running request once a successor of s takes it: a request asked in s
// itself starts at one.
func Continuations(s domain.Session) int {
	instance, _ := s.Instance()
	if activeTurnStart(s.Messages()) > 0 {
		return 1
	}
	return instance.Continuations + 1
}

// ContinuedNote is the console note the successor's first prompt carries:
// why it starts empty and what the predecessor did for the request, so the
// model goes on instead of starting over.
func ContinuedNote(predecessor domain.Session) string {
	messages := predecessor.Messages()
	var files, commands []string
	reads := 0
	for _, index := range turnPrompts(messages) {
		record := BuildTurnRecord(predecessor, index, 0, "", nil)
		for _, file := range record.Files {
			files = appendUnique(files, file)
		}
		commands = append(commands, record.Commands...)
		reads += record.Reads
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[AXLR] This session continues session %s, which reached the context cap: its conversation is not here.", predecessor.ID())
	start := activeTurnStart(messages)
	if !turnWorked(messages, start) {
		b.WriteString(" Nothing had been done yet for the request above.")
		if previous := previousTurn(messages, start); previous != "" {
			b.WriteString("\nThe exchange before it:\n" + previous)
		}
		return boundedNote(b.String())
	}
	b.WriteString(" The work on the request above had begun there. Go on from it: do not repeat what is done, and read a file again before you change it.")
	if len(files) > 0 {
		b.WriteString("\nFiles written: " + listed(files, handoffFiles))
	}
	if len(commands) > 0 {
		if extra := len(commands) - handoffCommands; extra > 0 {
			commands = append([]string{fmt.Sprintf("(%d earlier ones)", extra)}, commands[extra:]...)
		}
		b.WriteString("\nCommands run:")
		for _, command := range commands {
			b.WriteString("\n- " + bounded(command, 200))
		}
	}
	if reads > 0 {
		fmt.Fprintf(&b, "\nCalls that read or searched: %d.", reads)
	}
	if said := lastSaid(messages[start:]); said != "" {
		b.WriteString("\nWhat you last said there: " + said)
	}
	return boundedNote(b.String())
}

// previousTurn is the exchange before the turn that starts at start.
func previousTurn(messages []root.Message, start int) string {
	if start <= 0 {
		return ""
	}
	earlier := messages[:start]
	asked := excerpt(strings.TrimSpace(turnPrompt(earlier)), turnExcerptBytes)
	if asked == "" {
		return ""
	}
	out := "Person: " + Redact(asked)
	if said := lastSaid(earlier[activeTurnStart(earlier):]); said != "" {
		out += "\nYou: " + said
	}
	return out
}

// lastSaid is the last text the model wrote, without secrets.
func lastSaid(messages []root.Message) string {
	for i := len(messages) - 1; i >= 0; i-- {
		if text := strings.TrimSpace(string(messages[i].Content)); messages[i].Role == root.RoleAssistant && text != "" {
			return Redact(excerpt(text, handoffSaid))
		}
	}
	return ""
}

// listed joins the first limit names and counts the rest.
func listed(names []string, limit int) string {
	if extra := len(names) - limit; extra > 0 {
		return strings.Join(names[:limit], ", ") + fmt.Sprintf(" and %d more", extra)
	}
	return strings.Join(names, ", ")
}

func boundedNote(note string) string { return bounded(note, domain.MaxHandoffBytes-len("…")) }
