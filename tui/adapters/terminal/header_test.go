package terminal

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

func TestHeaderIsOneRowWithSessionPlugins(t *testing.T) {
	home, _ := os.UserHomeDir()
	s := domain.SessionState{ID: "0123456789abcdef0123456789abcdef", Model: "z-ai/glm", Workspace: domain.Workspace(filepath.Join(home, "work"))}
	for _, id := range []string{"made", "kmp", "made", "microsoft-docs-microsoft-learn", "zeta"} {
		s.ToolSnapshot = append(s.ToolSnapshot, domain.AvailableTool{Identity: domain.ToolIdentity{Kind: domain.ToolKindPlugin, Plugin: root.PluginRef{PluginID: root.PluginID(id), ToolName: "t"}}})
	}
	view := ansi.Strip(Header{State: s}.View(100, Theme{Monochrome: true}))
	if strings.Contains(view, "\n") || ansi.StringWidth(view) != 100 {
		t.Fatalf("header is not one full-width row: %q", view)
	}
	for _, want := range []string{"AXLR", "z-ai/glm", "~" + string(filepath.Separator) + "work", "kmp", "made", "microsoft-docs-microsoft-learn", "+1"} {
		if !strings.Contains(view, want) {
			t.Fatalf("header %q lacks %q", view, want)
		}
	}
	if strings.Count(view, "made") != 1 {
		t.Fatalf("plugins are not deduplicated: %q", view)
	}
}

// A short row keeps the workspace's last segments and its branch before it
// cuts plugin names; the path is written from the home directory.
func TestHeaderShortensThePathBeforeThePlugins(t *testing.T) {
	home, _ := os.UserHomeDir()
	sep := string(filepath.Separator)
	s := domain.SessionState{ID: "0123456789abcdef0123456789abcdef", Model: "anthropic/claude-haiku-5.5", Workspace: domain.Workspace(filepath.Join(home, "claude-1000", "-home-gx10a-Documents", "scratchpad", "ws"))}
	for _, id := range []string{"kmp", "microsoft-docs-microsoft-learn"} {
		s.ToolSnapshot = append(s.ToolSnapshot, domain.AvailableTool{Identity: domain.ToolIdentity{Kind: domain.ToolKindPlugin, Plugin: root.PluginRef{PluginID: root.PluginID(id), ToolName: "t"}}})
	}
	git := &GitState{Branch: "main", Dirty: true}
	theme := Theme{Monochrome: true}
	for _, tc := range []struct {
		width int
		want  []string
	}{
		{200, []string{"~" + sep + "claude-1000" + sep + "-home-gx10a-Documents" + sep + "scratchpad" + sep + "ws  git: main*", "[OK] microsoft-docs-microsoft-learn"}},
		{120, []string{"…" + sep + "scratchpad" + sep + "ws  git: main*", "[OK] microsoft-docs-microsoft-learn"}},
		{90, []string{"…" + sep + "ws  git: main*", "[OK] microsoft-doc…"}},
	} {
		view := ansi.Strip(Header{State: s, Git: git}.View(tc.width, theme))
		for _, want := range tc.want {
			if !strings.Contains(view, want) || ansi.StringWidth(view) != tc.width {
				t.Fatalf("width %d: %q lacks %q", tc.width, view, want)
			}
		}
	}
	if got := pathTail("/tmp/a", 2); got != "/tmp/a" {
		t.Fatalf("short path %q", got)
	}
}

// The header's logo is each letter of "AXLR" on a tile of its wordmark
// colour; a monochrome terminal writes it.
func TestHeaderLogoTilesEachLetterInItsWordmarkColour(t *testing.T) {
	brand := Theme{ID: domain.ThemeInk}.Brand()
	if got := ansi.Strip(brand); got != " A  X  L  R " {
		t.Fatalf("logo reads %q", got)
	}
	for _, sgr := range []string{"48;2;184;92;56m", "48;2;217;123;45m", "48;2;107;74;46m", "48;2;201;176;140m"} {
		if !strings.Contains(brand, sgr) {
			t.Fatalf("logo %q lacks tile %q", brand, sgr)
		}
	}
	if got := (Theme{Monochrome: true}).Brand(); got != ">> AXLR" {
		t.Fatalf("monochrome logo is %q", got)
	}
}

// A wide row labels the model and the workspace; a short one drops the
// labels before it cuts plugin names.
func TestHeaderLabelsTheModelAndTheWorkspace(t *testing.T) {
	s := domain.SessionState{ID: "0123456789abcdef0123456789abcdef", Model: "z-ai/glm", Workspace: "/srv/ws"}
	if view := ansi.Strip(Header{State: s}.View(100, Theme{Monochrome: true})); !strings.Contains(view, "model: z-ai/glm  workspace: /srv/ws") {
		t.Fatalf("header %q lacks the labels", view)
	}
	es := Theme{Monochrome: true, Locale: Spanish}
	if view := ansi.Strip(Header{State: s}.View(100, es)); !strings.Contains(view, "modelo: z-ai/glm  espacio de trabajo: /srv/ws") {
		t.Fatalf("header %q lacks the Spanish labels", view)
	}
	if view := ansi.Strip(Header{State: s}.View(30, Theme{Monochrome: true})); strings.Contains(view, "model:") || !strings.Contains(view, "z-ai/glm  /srv/ws") {
		t.Fatalf("short header %q kept the labels", view)
	}
}

// The header carries the session's about, the store's memory count and
// the live MADE instance after the branch, and drops them first when the
// row is short (decision J2).
func TestHeaderShowsTheAboutTheMemoriesAndTheInstance(t *testing.T) {
	s := domain.SessionState{ID: "0123456789abcdef0123456789abcdef", Workspace: "/home/me/AXLR", Model: "anthropic/claude-haiku-5.5", Instance: &domain.SessionInstance{Instance: "axlr-session-0123"}}
	theme := Theme{Monochrome: true}
	view := ansi.Strip(Header{State: s, About: "project:AXLR", Memories: 12, MemoriesKnown: true}.View(160, theme))
	for _, want := range []string{"project:AXLR", "12 memory writes", "MADE instance open"} {
		if !strings.Contains(view, want) {
			t.Fatalf("header lacks %q: %s", want, view)
		}
	}
	fresh := ansi.Strip(Header{State: s, About: "project:AXLR", Memories: 0, MemoriesKnown: true}.View(160, theme))
	if !strings.Contains(fresh, "new project") {
		t.Fatalf("header: %s", fresh)
	}
	narrow := ansi.Strip(Header{State: s, About: "project:AXLR", Memories: 12, MemoriesKnown: true}.View(60, theme))
	if strings.Contains(narrow, "12 memory writes") || !strings.Contains(narrow, "claude-haiku-5.5") {
		t.Fatalf("narrow header kept the memory segment: %s", narrow)
	}
}

// On 14 October 2026 the header showed no "● kmp ● made" nor the MADE
// instance until the first prompt, at launch and after /new, although MADE
// had connected at launch: the engines the launch connected show until a
// turn's catalog names the session's plugins.
func TestHeaderShowsTheLaunchEnginesBeforeTheFirstPrompt(t *testing.T) {
	session, err := domain.NewSession("0123456789abcdef0123456789abcdef", testWorkspace(), "model")
	if err != nil {
		t.Fatal(err)
	}
	m := update(New(Dependencies{Session: &session, Monochrome: true, EngineFacts: map[string][]EngineFact{"made": nil, "kmp": nil}}), tea.WindowSizeMsg{Width: 160, Height: 30})
	defer m.zones.Close()
	view := ansi.Strip(m.Header.View(160, m.Theme))
	if !strings.Contains(view, "kmp  ") || !strings.Contains(view, " made") || !strings.Contains(view, "MADE instance at the first prompt") {
		t.Fatalf("header before the first prompt: %s", view)
	}
	s := m.Header.State
	s.ToolSnapshot = []domain.AvailableTool{{Identity: domain.ToolIdentity{Kind: domain.ToolKindPlugin, Plugin: root.PluginRef{PluginID: "kmp", ToolName: "t"}}}}
	s.Messages = []root.Message{{Role: root.RoleUser, Content: "hola"}}
	if view := ansi.Strip(Header{State: s, Engines: m.Header.Engines}.View(160, m.Theme)); strings.Contains(view, "made") {
		t.Fatalf("the launch's engines outlived the session's catalog: %s", view)
	}
}
