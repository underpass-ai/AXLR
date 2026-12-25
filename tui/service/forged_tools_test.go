package service

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/underpass-ai/AXLR/tui/adapters/catalog"
	"github.com/underpass-ai/AXLR/tui/adapters/storage"
	"github.com/underpass-ai/AXLR/tui/application"
)

// signedCatalog serves the repository's catalog, signed by the test's key.
type signedCatalog struct {
	url, key string
	// other makes the tool's program another one than the index names.
	other atomic.Bool
}

const catalogProgram = "/tools/politics_civics/seat_allocation/seat_allocation.py"

func serveSignedCatalog(t testing.TB) *signedCatalog {
	t.Helper()
	root := filepath.Join("..", "..", "catalog")
	index, err := os.ReadFile(filepath.Join(root, "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key := catalog.PublicKey{ID: [8]byte{1}, Key: public}
	signature := catalog.Sign(private, key.ID, index, "timestamp:1760000000\tfile:index.json", true)
	served := &signedCatalog{key: key.String()}
	files := http.FileServer(http.Dir(root))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/index.json":
			_, _ = w.Write(index)
		case r.URL.Path == "/index.json.minisig":
			_, _ = w.Write(signature)
		case r.URL.Path == catalogProgram && served.other.Load():
			_, _ = w.Write([]byte("print('something else')\n"))
		default:
			files.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(server.Close)
	served.url = server.URL + "/index.json"
	return served
}

// tools are the forged and catalog tools a service keeps under state.
func (c *signedCatalog) tools(t testing.TB, state string) application.CatalogUseCase {
	t.Helper()
	forged, err := storage.NewForgedToolStore(filepath.Join(state, "forged-tools"))
	if err != nil {
		t.Fatal(err)
	}
	return application.CatalogUseCase{Forge: forged, Catalog: &catalog.Client{Dir: filepath.Join(state, "catalog"), Entries: []catalog.Catalog{{Name: "axlr", URL: c.url, PublicKey: c.key}}}}
}

func finishedCall(t *testing.T, client *http.Client, url, id string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		_, call := answerOf(t, apiRequest(t, client, "GET", url+"/v1/tool-calls/"+id, "", ""))
		if status := call["status"]; status != "pending_approval" && status != "running" {
			return call
		}
		if time.Now().After(deadline) {
			t.Fatalf("the call never ended: %v", call["status"])
		}
		time.Sleep(10 * time.Millisecond)
	}
}

const installBody = `{"tool_id":"axlr/seat_allocation","version":"1.0.0"}`

// An install waits for an approver, who reads the program first; the same
// key asks once, and a tool installed is still there for the next process.
func TestACatalogToolInstallsWhenAnApproverSaysSo(t *testing.T) {
	served := serveSignedCatalog(t)
	var state, workspace string
	s, ts, client, unmapped := testServerWith(t, func(cfg Config, deps *Dependencies) {
		state, workspace = cfg.StateDir, cfg.Workspace
		deps.ForgedTools = served.tools(t, state)
	})
	status, found := answerOf(t, apiRequest(t, client, "GET", ts.URL+"/v1/catalog-tools?query=seat+allocation&limit=1", "", ""))
	tools, _ := found["tools"].([]any)
	if status != 200 || len(tools) != 1 || tools[0].(map[string]any)["tool_id"] != "axlr/seat_allocation" {
		t.Fatalf("%d %v", status, found)
	}
	status, created := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/catalog-installs", installBody, "install-key-123456"))
	if status != 202 || created["status"] != "pending_approval" {
		t.Fatalf("%d %v", status, created)
	}
	id := created["call_id"].(string)
	if _, again := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/catalog-installs", installBody, "install-key-123456")); again["call_id"] != id {
		t.Fatalf("the same key asked for another install: %v", again)
	}
	if status, _ := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/catalog-installs", `{"tool_id":"axlr/seat_allocation","version":"9.9.9"}`, "install-key-123456")); status != 409 {
		t.Fatalf("a reused key answered %d", status)
	}
	_, pending := answerOf(t, apiRequest(t, client, "GET", ts.URL+"/v1/tool-calls/"+id, "", ""))
	shown, _ := json.Marshal(pending["install"])
	if !strings.Contains(string(shown), "import ") || !strings.Contains(string(shown), "python3") {
		t.Fatalf("the approver cannot read what it installs: %.300s", shown)
	}
	installed := filepath.Join(workspace, ".axlr", "tools", "seat_allocation", "seat_allocation.py")
	if _, err := os.Stat(installed); err == nil {
		t.Fatal("installed before the decision")
	}
	if status, _ := answerOf(t, apiRequest(t, unmapped, "GET", ts.URL+"/v1/forged-tools", "", "")); status != 403 {
		t.Fatalf("a client without a role read the tools: %d", status)
	}
	if status, body := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/tool-calls/"+id+"/decisions", `{"decision":"approve","expected_revision":1}`, "decide-key-1234567")); status != 202 {
		t.Fatalf("%d %v", status, body)
	}
	if call := finishedCall(t, client, ts.URL, id); call["status"] != "completed" {
		t.Fatalf("%v %v", call["status"], call["result"])
	}
	if _, err := os.Stat(installed); err != nil {
		t.Fatal(err)
	}
	// What the next process reads from the state directory.
	s.deps.ForgedTools = served.tools(t, state)
	_, listed := answerOf(t, apiRequest(t, client, "GET", ts.URL+"/v1/forged-tools", "", ""))
	kept, _ := listed["tools"].([]any)
	if len(kept) != 1 || kept[0].(map[string]any)["broken"] != nil || kept[0].(map[string]any)["origin"].(map[string]any)["version"] != "1.0.0" || listed["forging"] != false {
		t.Fatalf("%v", listed)
	}
	if err := os.WriteFile(installed, []byte("print('changed')\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, listed = answerOf(t, apiRequest(t, client, "GET", ts.URL+"/v1/forged-tools", "", ""))
	if listed["tools"].([]any)[0].(map[string]any)["broken"] == nil {
		t.Fatalf("a changed tool is shown intact: %v", listed)
	}
}

// A denied install writes nothing, and neither does one whose files stopped
// being the signed ones between the request and the decision.
func TestAnInstallThatIsDeniedOrTamperedWritesNothing(t *testing.T) {
	for _, tc := range []struct{ name, decision, status string }{{"denied", "deny", "rejected"}, {"tampered", "approve", "failed"}} {
		t.Run(tc.name, func(t *testing.T) {
			served := serveSignedCatalog(t)
			var workspace string
			_, ts, client, _ := testServerWith(t, func(cfg Config, deps *Dependencies) {
				workspace, deps.ForgedTools = cfg.Workspace, served.tools(t, cfg.StateDir)
			})
			_, created := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/catalog-installs", installBody, "install-key-123456"))
			id, _ := created["call_id"].(string)
			served.other.Store(true)
			answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/tool-calls/"+id+"/decisions", `{"decision":"`+tc.decision+`","expected_revision":1}`, "decide-key-1234567"))
			if call := finishedCall(t, client, ts.URL, id); call["status"] != tc.status {
				t.Fatalf("%v %v", call["status"], call["result"])
			}
			if _, err := os.Stat(filepath.Join(workspace, ".axlr", "tools", "seat_allocation")); err == nil {
				t.Fatal("something was installed")
			}
			// Tampered from the start, it does not even wait for a decision.
			status, body := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/catalog-installs", installBody, "install-key-second1"))
			if status != 422 || errorCode(body) != "invalid_tool" {
				t.Fatalf("%d %v", status, body)
			}
		})
	}
}

func TestCatalogOperationsRefuseWhatTheyCannotDo(t *testing.T) {
	served := serveSignedCatalog(t)
	_, ts, client, _ := testServerWith(t, func(cfg Config, deps *Dependencies) { deps.ForgedTools = served.tools(t, cfg.StateDir) })
	for body, want := range map[string]int{
		`{"tool_id":"seat_allocation","version":"1.0.0"}`:       422,
		`{"tool_id":"axlr/seat_allocation"}`:                    422,
		`{"tool_id":"other/seat_allocation","version":"1.0.0"}`: 422,
		`{"tool_id":"axlr/no_such_tool","version":"1.0.0"}`:     422,
	} {
		if status, answer := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/catalog-installs", body, "install-key-123456")); status != want {
			t.Fatalf("%s: %d %v", body, status, answer)
		}
	}
	if status, _ := answerOf(t, apiRequest(t, client, "GET", ts.URL+"/v1/catalog-tools?limit=0", "", "")); status != 400 {
		t.Fatalf("limit 0 answered %d", status)
	}
	_, off, offClient, _ := testServer(t)
	for _, path := range []string{"/v1/forged-tools", "/v1/catalog-tools"} {
		if status, body := answerOf(t, apiRequest(t, offClient, "GET", off.URL+path, "", "")); status != 409 || errorCode(body) != "forged_tools_disabled" {
			t.Fatalf("%s: %d %v", path, status, body)
		}
	}
}

// Forging needs a sandbox no command skips, or the operator's word.
func TestForgingNeedsARequiredSandboxOrTheOperatorsWord(t *testing.T) {
	for mode, installOnly := range map[string]bool{"": true, "off": true, "auto": true, "required": false} {
		if got := (Config{}).InstallOnly(storage.ExecSandboxSettings{Mode: mode}); got != installOnly {
			t.Fatalf("mode %q: %v", mode, got)
		}
		if (Config{AllowUnconfinedForging: true}).InstallOnly(storage.ExecSandboxSettings{Mode: mode}) {
			t.Fatalf("mode %q ignores the operator", mode)
		}
	}
}
