package ceremonyhost

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/underpass-ai/AXLR/tui/application"
)

// compareBytes is the kmp_relate budget of one page: the console compacts
// the packet. comparePages bounds how many pages it follows.
const (
	compareBytes = 9000
	comparePages = 12
)

var _ application.MemoryComparePort = Memory{}

// Compare reads kmp_relate between the session's about and the others
// (decision D7 of the lifecycle integration design): what is declared
// between them, what KMP proposes from shared coordinates, and how many
// entries it read. It writes nothing; a proposal is a reading.
func (m Memory) Compare(ctx context.Context, request application.CompareRequest) (application.CompareResult, error) {
	about := strings.TrimSpace(request.About)
	if about == "" {
		return application.CompareResult{}, errors.New("compare needs the session's about")
	}
	abouts := []string{about}
	for _, other := range request.Others {
		if other = strings.TrimSpace(other); other != "" && !slices.Contains(abouts, other) {
			abouts = append(abouts, other)
		}
	}
	if len(abouts) < 2 {
		return application.CompareResult{}, errors.New("/memory compare needs at least one other about")
	}
	arguments := map[string]any{"about": about, "dimensions": map[string]any{"scope": "abouts", "abouts": abouts}, "budget": map[string]any{"max_bytes": compareBytes}}
	out := application.CompareResult{Abouts: abouts, Facts: map[string]int{}}
	// kmp_relate pages its packet (facts, then declared, coordinate,
	// tensions and proposed): the console follows next_cursor, up to
	// comparePages, and says when it stopped short. Until 30 November 2026
	// it read the first page alone, which held only facts, and said KMP
	// declared nothing (issue #270).
	for page := 0; ; page++ {
		result, err := callPlugin(ctx, m.Tools, "kmp", "kmp_relate", arguments)
		if err != nil {
			var refused *refusal
			if errors.As(err, &refused) {
				return application.CompareResult{}, fmt.Errorf("KMP refused the comparison (%s): %s", refused.Code, bounded(refused.Message, 400))
			}
			return application.CompareResult{}, err
		}
		if summary, _ := result["summary"].(string); out.Summary == "" {
			out.Summary = bounded(summary, 400)
		}
		out.Declared = append(out.Declared, relationsOf(result["declared"])...)
		out.Proposals = append(out.Proposals, relationsOf(result["coordinate"])...)
		facts, _ := result["facts"].([]any)
		for _, raw := range facts {
			fact, _ := raw.(map[string]any)
			if name, _ := fact["about"].(string); name != "" {
				out.Facts[name]++
			}
		}
		paging, _ := result["page"].(map[string]any)
		more, _ := paging["has_more"].(bool)
		cursor, _ := paging["next_cursor"].(string)
		if !more || cursor == "" {
			return out, nil
		}
		if page+1 >= comparePages {
			out.Partial = true
			return out, nil
		}
		arguments["page"] = map[string]any{"cursor": cursor}
	}
}

// relationsOf reads kmp_relate's declared relations and coordinate
// proposals, which name their kind as rel or kind.
func relationsOf(raw any) []application.MemoryRelation {
	items, _ := raw.([]any)
	var out []application.MemoryRelation
	for _, item := range items {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		rel, _ := entry["rel"].(string)
		if rel == "" {
			rel, _ = entry["kind"].(string)
		}
		from, _ := entry["from"].(string)
		to, _ := entry["to"].(string)
		why, _ := entry["why"].(string)
		dimension, _ := entry["dimension"].(string)
		scope, _ := entry["scope_id"].(string)
		if from == "" || to == "" {
			continue
		}
		out = append(out, application.MemoryRelation{From: from, To: to, Rel: rel, Why: bounded(why, 300), Dimension: dimension, Scope: scope})
	}
	return out
}
