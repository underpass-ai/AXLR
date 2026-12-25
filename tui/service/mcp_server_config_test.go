package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/plugins"
	"github.com/underpass-ai/AXLR/tui/adapters/axlr"
	"github.com/underpass-ai/AXLR/tui/domain"
)

func TestMCPServersAreValidatedWithoutShowingTheirURL(t *testing.T) {
	token := filepath.Join(t.TempDir(), "token")
	for name, tc := range map[string]struct {
		servers []MCPServerConfig
		valid   bool
	}{
		"none":               {nil, true},
		"plain":              {[]MCPServerConfig{{Name: "tickets", URL: "http://tickets:8080/mcp"}}, true},
		"token over https":   {[]MCPServerConfig{{Name: "tickets", URL: "https://tickets/mcp", BearerTokenFile: token, Approval: "auto"}}, true},
		"token to this host": {[]MCPServerConfig{{Name: "tickets", URL: "http://127.0.0.1:1/mcp", BearerTokenFile: token}}, true},
		"token in clear":     {[]MCPServerConfig{{Name: "tickets", URL: "http://tickets/mcp", BearerTokenFile: token}}, false},
		"relative token":     {[]MCPServerConfig{{Name: "tickets", URL: "https://tickets/mcp", BearerTokenFile: "token"}}, false},
		"an engine's name":   {[]MCPServerConfig{{Name: "kmp", URL: "https://tickets/mcp"}}, false},
		"twice":              {[]MCPServerConfig{{Name: "a", URL: "https://a/mcp"}, {Name: "a", URL: "https://b/mcp"}}, false},
		"no url":             {[]MCPServerConfig{{Name: "a"}}, false},
		"user in the url":    {[]MCPServerConfig{{Name: "a", URL: "https://user:hidden@a/mcp"}}, false},
		"unknown approval":   {[]MCPServerConfig{{Name: "a", URL: "https://a/mcp", Approval: "always"}}, false},
		"too many":           {make([]MCPServerConfig, maxMCPServers+1), false},
	} {
		cfg := validConfig(t.TempDir())
		cfg.MCPServers = tc.servers
		err := cfg.Validate()
		if (err == nil) != tc.valid || err != nil && strings.Contains(err.Error(), "hidden") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// tokenServer is an MCP server with one tool that answers only to a token.
type tokenServer struct {
	mu    sync.Mutex
	token string
	seen  int
}

func (s *tokenServer) wants(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.token = token
}

func (s *tokenServer) start(t *testing.T) string {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "tickets", Version: "1"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "find_ticket"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "found"}}}, nil, nil
	})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.seen++
		allowed := r.Header.Get("Authorization") == "Bearer "+s.token
		s.mu.Unlock()
		if !allowed {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	return ts.URL
}

// registered composes the configuration's extra servers as axlr-serve does,
// without the engines.
func registered(t *testing.T, servers ...MCPServerConfig) (*plugins.Manager, *axlr.PluginManager) {
	t.Helper()
	var registrations []plugins.Registration
	var profiles []domain.PluginProfile
	for _, server := range servers {
		registration, err := server.registration()
		if err != nil {
			t.Fatal(err)
		}
		registrations, profiles = append(registrations, registration), append(profiles, server.profile())
	}
	manager, err := plugins.NewManager(registrations)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { manager.Close() })
	return manager, axlr.NewPluginManager(manager, profiles, nil)
}

func TestTheBearerTokenIsReadForEachRequest(t *testing.T) {
	file := filepath.Join(t.TempDir(), "token")
	write := func(token string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(token+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	remote := &tokenServer{token: "first"}
	manager, _ := registered(t, MCPServerConfig{Name: "tickets", URL: remote.start(t), BearerTokenFile: file})
	discover := func() (int, error) {
		tools, err := manager.ListServer(context.Background(), "tickets")
		return len(tools), err
	}
	if _, err := discover(); err == nil {
		t.Fatal("a missing token file reached the server")
	} else if remote.seen != 0 {
		t.Fatalf("%d requests were sent without a token", remote.seen)
	}
	write("first")
	if tools, err := discover(); err != nil || tools != 1 {
		t.Fatalf("%d %v", tools, err)
	}
	remote.wants("second")
	write("second")
	if tools, err := discover(); err != nil || tools != 1 {
		t.Fatalf("the rotated token was not read: %d %v", tools, err)
	}
	write("two words")
	if _, err := discover(); err == nil {
		t.Fatal("a token with a space was sent")
	}
}

func TestARedirectTakesNoTokenElsewhere(t *testing.T) {
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	elsewhere := &tokenServer{token: "secret"}
	target := elsewhere.start(t)
	redirecting := httptest.NewServer(http.RedirectHandler(target, http.StatusTemporaryRedirect))
	defer redirecting.Close()
	manager, _ := registered(t, MCPServerConfig{Name: "tickets", URL: redirecting.URL, BearerTokenFile: file})
	if _, err := manager.ListServer(context.Background(), "tickets"); err == nil || elsewhere.seen != 0 {
		t.Fatalf("%v, %d requests followed the redirect", err, elsewhere.seen)
	}
}

// A server that does not answer leaves its tools out of the turn; the others
// stay, and ListServers says which is which.
func TestADeadServerCostsATurnOnlyItsTools(t *testing.T) {
	remote := &tokenServer{}
	remote.wants("t")
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte("t"), 0o600); err != nil {
		t.Fatal(err)
	}
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	manager, servers := registered(t, MCPServerConfig{Name: "dead", URL: dead.URL}, MCPServerConfig{Name: "tickets", URL: remote.start(t), BearerTokenFile: file, Approval: "auto"})
	var notes []string
	catalog := axlr.ToolCatalog{Plugins: manager, Profiles: servers.Profiles, Optional: axlr.NewOptionalServers([]root.PluginID{"dead", "tickets"}, func(line string) { notes = append(notes, line) })}
	for range 2 {
		tools, err := catalog.Snapshot(context.Background())
		found := 0
		for _, tool := range tools {
			if tool.Definition.Name == "find_ticket" {
				found++
			}
		}
		if err != nil || found != 1 {
			t.Fatalf("%d %v", found, err)
		}
	}
	// It rests after a failure: the second turn did not ask it again.
	if len(notes) != 1 || !strings.Contains(notes[0], "dead") || strings.Contains(notes[0], dead.URL) {
		t.Fatalf("%q", notes)
	}
	if _, err := (axlr.ToolCatalog{Plugins: manager, Profiles: servers.Profiles}).Snapshot(context.Background()); err == nil {
		t.Fatal("a required server that fails must still end the turn")
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := catalog.Snapshot(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("%v", err)
	}
	_, ts, client, _ := testServerWith(t, func(_ Config, deps *Dependencies) { deps.Servers = servers })
	status, body := answerOf(t, apiRequest(t, client, "GET", ts.URL+"/v1/servers", "", ""))
	listed, _ := body["servers"].([]any)
	if status != 200 || len(listed) != 2 {
		t.Fatalf("%d %v", status, body)
	}
	first, second := listed[0].(map[string]any), listed[1].(map[string]any)
	if first["name"] != "dead" || first["state"] != "unavailable" || first["required"] != false || second["state"] != "connected" || second["tools"] != 1.0 || second["approval"] != "auto" {
		t.Fatalf("%v", listed)
	}
}
