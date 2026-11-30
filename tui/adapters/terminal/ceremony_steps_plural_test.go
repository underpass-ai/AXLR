package terminal

import (
	"strings"
	"testing"

	"github.com/underpass-ai/AXLR/tui/application"
)

// Issue #271: a definition of one step reads "1 step" / "1 paso".
func TestCeremonyListCountsStepsInTheSingular(t *testing.T) {
	listed := []application.CeremonyDefinitionSummary{{Name: "axlr_session", Version: "1.0", Steps: 1}, {Name: "axlr_notes", Version: "1.1", Steps: 2}}
	for locale, want := range map[Locale][]string{English: {"axlr_session 1.0 · 1 step\n", "axlr_notes 1.1 · 2 steps\n"}, Spanish: {"axlr_session 1.0 · 1 paso\n", "axlr_notes 1.1 · 2 pasos\n"}} {
		got := ceremoniesContent(listed, nil, Theme{Locale: locale, Monochrome: true})
		for _, line := range want {
			if !strings.Contains(got, line) {
				t.Fatalf("%s: %q lacks %q", locale, got, line)
			}
		}
	}
}
