package ceremonyhost

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// Issue #270: kmp_relate pages its packet; /memory compare follows
// next_cursor with the selection unchanged, reads every page, and keeps
// KMP's summary.
func TestCompareReadsEveryPageOfRelate(t *testing.T) {
	var cursors []any
	m := Memory{Tools: memoryToolsFunc(func(_ context.Context, _ domain.ToolIdentity, args root.JSONValue) (domain.ToolOutcome, error) {
		var request map[string]any
		if err := json.Unmarshal(args.Bytes(), &request); err != nil {
			t.Fatal(err)
		}
		page, _ := request["page"].(map[string]any)
		cursors = append(cursors, page["cursor"])
		if request["about"] != "project:ws" || request["dimensions"] == nil {
			t.Fatalf("selection changed: %+v", request)
		}
		if len(cursors) == 1 {
			return packet(t, map[string]any{"summary": "Related 37 facts of 2 abouts on the default clock: 2 declared, 500 by coordinate, 0 in tension, 3 proposed",
				"facts": []any{map[string]any{"about": "project:ws", "ref": "a"}}, "declared": []any{}, "coordinate": []any{},
				"page": map[string]any{"has_more": true, "returned": 1, "total": 3, "next_cursor": "kmpr1:1:abc"}}), nil
		}
		return packet(t, map[string]any{"summary": "page two",
			"facts":      []any{map[string]any{"about": "ws:1", "ref": "b"}},
			"declared":   []any{map[string]any{"from": "a", "to": "b", "rel": "same_entity_as"}},
			"coordinate": []any{map[string]any{"from": "a", "to": "b", "kind": "before", "dimension": "session", "scope_id": "1"}},
			"page":       map[string]any{"has_more": false, "returned": 3, "total": 3}}), nil
	})}
	result, err := m.Compare(context.Background(), application.CompareRequest{About: "project:ws", Others: []string{"ws:1"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(cursors) != 2 || cursors[0] != nil || cursors[1] != "kmpr1:1:abc" {
		t.Fatalf("cursors %v", cursors)
	}
	if result.Partial || len(result.Declared) != 1 || len(result.Proposals) != 1 || result.Facts["project:ws"] != 1 || result.Facts["ws:1"] != 1 || !strings.Contains(result.Summary, "2 declared, 500 by coordinate") {
		t.Fatalf("result %+v", result)
	}
}

// A packet longer than the console follows is read up to comparePages and
// marked partial, never concluded from.
func TestCompareMarksAReadingItStoppedShort(t *testing.T) {
	calls := 0
	m := Memory{Tools: memoryToolsFunc(func(context.Context, domain.ToolIdentity, root.JSONValue) (domain.ToolOutcome, error) {
		calls++
		return packet(t, map[string]any{"facts": []any{}, "page": map[string]any{"has_more": true, "next_cursor": "kmpr1:x"}}), nil
	})}
	result, err := m.Compare(context.Background(), application.CompareRequest{About: "project:ws", Others: []string{"ws:1"}})
	if err != nil || !result.Partial || calls != comparePages {
		t.Fatalf("%+v %v calls %d", result, err, calls)
	}
}
