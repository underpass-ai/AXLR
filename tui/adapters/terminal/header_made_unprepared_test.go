package terminal

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// Issue #289: with a MADE entry this console cannot prepare, the header
// does not promise an instance at the first prompt.
func TestHeaderSaysMADEIsNotPrepared(t *testing.T) {
	s := domain.SessionState{ID: "0123456789abcdef0123456789abcdef", Workspace: "/home/me/AXLR", Model: "anthropic/claude-haiku-5.5"}
	theme := Theme{Monochrome: true}
	unprepared := ansi.Strip(Header{State: s, About: "project:AXLR", Engines: []string{"kmp", "made"}, MADEUnprepared: true}.View(160, theme))
	if strings.Contains(unprepared, "MADE instance at the first prompt") || !strings.Contains(unprepared, "MADE not prepared: see /mcp") {
		t.Fatalf("header: %s", unprepared)
	}
	prepared := ansi.Strip(Header{State: s, About: "project:AXLR", Engines: []string{"kmp", "made"}}.View(160, theme))
	if !strings.Contains(prepared, "MADE instance at the first prompt") {
		t.Fatalf("header: %s", prepared)
	}
}
