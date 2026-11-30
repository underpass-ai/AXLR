package terminal

import (
	"fmt"
	"strings"
	"testing"

	"github.com/underpass-ai/AXLR/tui/application"
)

// Issue #270: a partial reading says so and never concludes "no relation";
// KMP's own summary is shown; a long list says how many it left out.
func TestMemoryCompareContentSaysAPartialReading(t *testing.T) {
	theme := Theme{Monochrome: true}
	partial := memoryCompareContent(application.CompareResult{Abouts: []string{"project:ws", "ws:1"}, Facts: map[string]int{"project:ws": 6}, Partial: true, Summary: "Related 37 facts of 2 abouts: 2 declared, 500 by coordinate"}, theme)
	if strings.Contains(partial, "declares no relation") || !strings.Contains(partial, "more pages than the console read") || !strings.Contains(partial, "KMP: Related 37 facts of 2 abouts: 2 declared, 500 by coordinate") {
		t.Fatalf("partial:\n%s", partial)
	}
	var many []application.MemoryRelation
	for i := 0; i < maxShownRelations+5; i++ {
		many = append(many, application.MemoryRelation{From: fmt.Sprintf("a%d", i), To: "b", Rel: "before"})
	}
	long := memoryCompareContent(application.CompareResult{Abouts: []string{"project:ws", "ws:1"}, Facts: map[string]int{}, Proposals: many}, theme)
	if !strings.Contains(long, "… and 5 more") || strings.Contains(long, fmt.Sprintf("- a%d\n", maxShownRelations)) {
		t.Fatalf("long:\n%s", long)
	}
}
