package terminal

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// An engine that does not start has the attention mark in the header, also
// when the turn's tools lack it, and /update says why beside "up to date".
func TestAnEngineThatDoesNotStartIsShown(t *testing.T) {
	failing := map[string]string{}
	stub := &engineUpdaterStub{results: []application.EngineUpdateResult{{Engine: "made", Version: "0.25.0", Status: "current"}}}
	m := sized()
	defer m.Close()
	m.deps.EngineUpdates = stub
	m.deps.PluginFailures = func() map[string]string { return failing }
	m.Header.Engines = []string{"kmp", "made"}
	header := func() string { return strings.SplitN(ansi.Strip(m.View().Content), "\n", 2)[0] }
	connected, attention := m.Theme.Icon("connected"), m.Theme.Icon("attention")
	if row := header(); !strings.Contains(row, connected+" made") {
		t.Fatalf("header: %s", row)
	}
	failing["made"] = "connect MCP server \"made\": EOF: config.yaml:\nno such file"
	if row := header(); !strings.Contains(row, attention+" made") || !strings.Contains(row, connected+" kmp") {
		t.Fatalf("header: %s", row)
	}
	m.Composer.Input.SetValue("/update")
	next, cmd := m.Update(ControlIntent("send"))
	m = runUIOperation(next.(AppModel), cmd)
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "MADE does not start: connect MCP server") || !strings.Contains(view, "Up to date") {
		t.Fatalf("/update: %s", view)
	}
	session := domain.SessionState{ID: "0123456789abcdef0123456789abcdef", Workspace: "/w", Model: "m", ToolSnapshot: []domain.AvailableTool{pluginSnapshotTool("kmp")}}
	row := ansi.Strip(Header{State: session, Engines: []string{"kmp", "made"}, Failing: failing}.View(120, Theme{Monochrome: true}))
	if !strings.Contains(row, connected+" kmp") || !strings.Contains(row, attention+" made") {
		t.Fatalf("header after a turn: %s", row)
	}
}

func pluginSnapshotTool(id root.PluginID) domain.AvailableTool {
	return domain.AvailableTool{Identity: domain.ToolIdentity{Kind: domain.ToolKindPlugin, Plugin: root.PluginRef{PluginID: id}}}
}
