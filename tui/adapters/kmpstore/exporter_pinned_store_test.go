package kmpstore

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// Issue #269: a store an operator pinned or a program gave has no top
// level of its own; /memory save still writes the bundle in the
// workspace's checkout, from that store, and says "not a git checkout"
// only outside one.
func TestExportFromAPinnedStoreWritesTheCheckoutsBundle(t *testing.T) {
	top, workspace := checkout(t)
	pinned := filepath.Join(t.TempDir(), "kmp", "qa2")
	for name, selection := range map[string]Selection{
		"operator pin": Resolve(workspace, []string{DataDirVariable + "=" + pinned}, t.TempDir()),
		"--kmp-store":  Given(pinned),
	} {
		var runs [][]string
		var stores []string
		e := Exporter{Workspace: workspace, CLI: CLI{Binary: "/opt/kmp/bin/kmp-mcp", Run: func(_ context.Context, _ string, args, env []string) ([]byte, error) {
			runs = append(runs, args)
			stores = append(stores, Value(env, DataDirVariable))
			return []byte(`{"event_count":3}`), nil
		}}}
		path, events, err := e.Export(context.Background(), selection, "project:AXLR", nil)
		if err != nil || path != filepath.Join(top, filepath.FromSlash(BundlePath)) || events != 3 {
			t.Fatalf("%s: %q %d %v", name, path, events, err)
		}
		if len(stores) != 1 || stores[0] != pinned {
			t.Fatalf("%s: exported from %v", name, stores)
		}
	}
	outside := Exporter{Workspace: t.TempDir(), CLI: CLI{Binary: "/opt/kmp/bin/kmp-mcp"}}
	if _, _, err := outside.Export(context.Background(), Given(pinned), "project:AXLR", nil); err == nil || !strings.Contains(err.Error(), "not a git checkout") {
		t.Fatalf("outside a checkout: %v", err)
	}
}
