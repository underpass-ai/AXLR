package madesetup

import (
	"context"
	"strings"
	"testing"

	"github.com/underpass-ai/AXLR/tui/adapters/storage"
)

// Issue #278: a trusted host that is no work identity has no work grant
// to name, and the preparation says what fixes it, not "press P".
func TestAnExplicitHostNamesNoGrantAndSaysHowToFixIt(t *testing.T) {
	if got := WorkGrantFor(""); got != "" {
		t.Fatalf("a grant for no identity: %q", got)
	}
	if got := WorkGrantFor("axlr-work-1"); !strings.HasPrefix(got, WorkGrantID+"-") {
		t.Fatalf("grant %q", got)
	}
	if got := WorkIdentity("/x/mcp.json", []string{hostIdentityKey + "=made-local-host-371b"}); got != "" {
		t.Fatalf("identity %q", got)
	}
	engine := &fakeEngine{}
	path := madeConfig(t, embeddedLauncher, map[string]string{hostIdentityKey: "made-local-host-371b"})
	p := &Preparer{ConfigPath: path, Getenv: func(string) string { return "/home/test" }, Store: &storage.MCPConfigStore{Path: path}, Call: engine.call}
	result, err := p.Prepare(context.Background())
	if err != nil || result.Status != "unsupported" || !strings.Contains(result.Detail, "made-local-host-371b") || !strings.Contains(result.Detail, "remove it from the entry in mcp.json") || len(engine.calls) != 0 {
		t.Fatalf("%+v %v", result, err)
	}
}
