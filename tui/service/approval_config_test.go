package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

func TestApprovalConfigNeedsAnOptInForLocalEffects(t *testing.T) {
	auto, manual := domain.ApprovalAuto, domain.ApprovalManual
	for name, tc := range map[string]struct {
		approvals ApprovalConfig
		valid     bool
	}{
		"empty":              {ApprovalConfig{}, true},
		"reads and a plugin": {ApprovalConfig{Plugins: map[string]domain.ApprovalMode{"kmp": auto, "made": manual}, LocalTools: map[string]domain.ApprovalMode{"local_read": auto, "local_exec": manual}}, true},
		"exec":               {ApprovalConfig{LocalTools: map[string]domain.ApprovalMode{"local_exec": auto}}, false},
		"write":              {ApprovalConfig{LocalTools: map[string]domain.ApprovalMode{"local_write": auto}}, false},
		"edit":               {ApprovalConfig{LocalTools: map[string]domain.ApprovalMode{"local_edit": auto}}, false},
		"exec, opted in":     {ApprovalConfig{LocalTools: map[string]domain.ApprovalMode{"local_exec": auto}, AllowLocalEffects: true}, true},
		"unknown tool":       {ApprovalConfig{LocalTools: map[string]domain.ApprovalMode{"local_delete": manual}}, false},
		"unknown plugin":     {ApprovalConfig{Plugins: map[string]domain.ApprovalMode{"other": auto}}, false},
		"unknown mode":       {ApprovalConfig{Plugins: map[string]domain.ApprovalMode{"kmp": "always"}}, false},
	} {
		cfg := validConfig(t.TempDir())
		cfg.Approvals = tc.approvals
		if err := cfg.Validate(); (err == nil) != tc.valid {
			t.Errorf("%s: %v", name, err)
		}
	}
	cfg := validConfig(t.TempDir())
	cfg.Approvals.Plugins = map[string]domain.ApprovalMode{"kmp": auto}
	_, profiles, err := EngineRegistrations(cfg)
	if err != nil || profiles[0].Approval != auto || profiles[1].Approval != manual {
		t.Fatalf("%+v %v", profiles, err)
	}
}

// enginePolicy answers for the plugins as the plugin manager does.
type enginePolicy map[root.PluginID]bool

func (p enginePolicy) AutoApproves(id domain.ToolIdentity) bool { return p[id.Plugin.PluginID] }

func TestGetApprovalPolicyShowsThePolicyInForce(t *testing.T) {
	c := newParityClients(t)
	read := func() string {
		got := c.call(t, "mcp", "GetApprovalPolicy", `{}`)
		if got.StatusCode != 200 {
			t.Fatalf("%+v", got)
		}
		return string(got.Body)
	}
	if got := read(); strings.Count(got, `"direct":"manual"`) != 6 || !strings.Contains(got, `{"direct":"manual","session":"auto","tool":"local_read"}`) || !strings.Contains(got, `{"direct":"manual","session":"manual","tool":"local_exec"}`) || strings.Count(got, `"approval":"manual"`) != 2 || !strings.Contains(got, `"delete-outside-workspace"`) {
		t.Fatal(got)
	}
	c.s.deps.Approval = ApprovalConfig{LocalTools: map[string]domain.ApprovalMode{"local_exec": domain.ApprovalAuto}}.Policy(enginePolicy{"made": true})
	if got := read(); !strings.Contains(got, `{"direct":"auto","session":"auto","tool":"local_exec"}`) || !strings.Contains(got, `{"direct":"manual","session":"manual","tool":"local_write"}`) || !strings.Contains(got, `{"approval":"auto","plugin_id":"made"}`) || !strings.Contains(got, `{"approval":"manual","plugin_id":"kmp"}`) {
		t.Fatal(got)
	}
}

// An automatic approval in a session is audited and journaled before the
// call runs; a destructive command and a restricted mode still wait.
func TestAutomaticApprovalsAreAuditedAndJournaledFirst(t *testing.T) {
	policy := ApprovalConfig{LocalTools: map[string]domain.ApprovalMode{"local_exec": domain.ApprovalAuto}}.Policy(nil)
	s, ts, client, _ := testServerWith(t, func(_ Config, deps *Dependencies) {
		deps.Start.Continue.Models = promptedModel{}
		deps.Resolve.Continue.Models = promptedModel{}
		deps.Start.Approval, deps.Resolve.Approval, deps.Approval = policy, policy, policy
	})
	run := func(mode, call string) []string {
		t.Helper()
		status, created := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/sessions", `{"model":"test/model","mode":"`+mode+`"}`, ""))
		if status != 201 {
			t.Fatalf("%d %v", status, created)
		}
		id := created["id"].(string)
		prompt := strings.ReplaceAll(call, `"`, `\"`)
		if status, body := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/sessions/"+id+"/turns", `{"prompt":"`+prompt+`","expected_revision":1}`, "turn-"+id)); status != 202 {
			t.Fatalf("%d %v", status, body)
		}
		return eventKinds(journalUntil(t, s, id, "approval.required", "turn.completed", "turn.interrupted", "operation.failed"))
	}
	audits := func() int {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(s.Config.StateDir, "audit", "audit.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Count(string(data), `"action":"approval.automatic"`)
	}
	echo := `local_exec {"program":"echo","args":["hello"]}`
	kinds := strings.Join(run("normal", echo), " ")
	automatic, completed := strings.Index(kinds, "approval.automatic"), strings.Index(kinds, "tool.completed")
	if automatic < 0 || automatic > completed || !strings.HasSuffix(kinds, "turn.completed") || audits() != 1 {
		t.Fatalf("%s, %d audited", kinds, audits())
	}
	// The loop's own reads are no policy's decision.
	if kinds := strings.Join(run("normal", `local_read {"path":"sample.txt"}`), " "); strings.Contains(kinds, "approval.automatic") || !strings.HasSuffix(kinds, "turn.completed") {
		t.Fatal(kinds)
	}
	for mode, call := range map[string]string{"review": echo, "normal": `local_exec {"program":"rm","args":["-rf","/etc"]}`} {
		if kinds := strings.Join(run(mode, call), " "); strings.Contains(kinds, "approval.automatic") || !strings.HasSuffix(kinds, "approval.required") {
			t.Errorf("%s %s: %s", mode, call, kinds)
		}
	}
	if audits() != 1 {
		t.Fatalf("%d audited", audits())
	}
	// With the audit gone the approved call does not run.
	_ = s.audit.Close()
	if kinds := strings.Join(run("normal", echo), " "); strings.Contains(kinds, "approval.automatic") || !strings.HasSuffix(kinds, "operation.failed") {
		t.Fatal(kinds)
	}
}

// A direct call follows the destructive list too.
func TestADirectDestructiveCommandWaitsUnderAnAutomaticPolicy(t *testing.T) {
	for body, want := range map[string]string{
		`{"tool":"local_exec","arguments":{"program":"echo","args":["hello"]}}`:    `"decision":"auto_approve"`,
		`{"tool":"local_exec","arguments":{"program":"rm","args":["-rf","/etc"]}}`: "",
	} {
		s, ts, client, _ := testServer(t)
		s.deps.Approval = ApprovalConfig{LocalTools: map[string]domain.ApprovalMode{"local_exec": domain.ApprovalAuto}}.Policy(nil)
		id := createDirectCall(t, client, ts.URL, body)
		call, err := s.calls.Load(id)
		if err != nil {
			t.Fatal(err)
		}
		if automatic := call.Approver == "policy:auto"; automatic != (want != "") {
			t.Errorf("%s: %+v", body, call)
		}
		data, err := os.ReadFile(filepath.Join(s.Config.StateDir, "audit", "audit.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.Lines(string(data)) {
			if strings.Contains(line, id) && strings.Contains(line, "tool_call.create") && strings.Contains(line, "auto_approve") != (want != "") {
				t.Errorf("%s: %s", body, line)
			}
		}
	}
}
