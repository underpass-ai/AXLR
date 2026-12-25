package service

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/adapters/storage"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// pricedModel reports a dollar of cost for each request.
type pricedModel struct{}

func (pricedModel) Stream(context.Context, root.CompletionRequest, func(root.Text) error) (root.CompletionResult, error) {
	return root.CompletionResult{Message: root.Message{Role: root.RoleAssistant, Content: "done"}, Usage: &root.TokenUsage{PromptTokens: 1, CompletionTokens: 1, Cost: 1, CostKnown: true}}, nil
}

func TestASessionPastItsLimitStopsUntilAnApproverGrantsMore(t *testing.T) {
	s, ts, client, _ := testServerWith(t, func(cfg Config, deps *Dependencies) {
		sessions, err := OpenSessions(cfg)
		if err != nil {
			t.Fatal(err)
		}
		deps.Sessions = sessions
		deps.Start.Continue.Models = pricedModel{}
		deps.Start.Continue.Usage, deps.Start.Continue.MaxSessionUSD = sessions.Usage(), 1
	})
	_, created := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/sessions", `{"model":"test/model"}`, ""))
	id := created["id"].(string)
	url := ts.URL + "/v1/sessions/" + id
	turn := func(key, end string) []Event {
		t.Helper()
		_, session := answerOf(t, apiRequest(t, client, "GET", url, "", ""))
		revision, _ := json.Marshal(session["revision"])
		if status, body := answerOf(t, apiRequest(t, client, "POST", url+"/turns", `{"prompt":"go","expected_revision":`+string(revision)+`}`, key)); status != 202 {
			t.Fatalf("%d %v", status, body)
		}
		return journalUntil(t, s, id, end)
	}
	limits := func() map[string]any {
		t.Helper()
		status, body := answerOf(t, apiRequest(t, client, "GET", url+"/limits", "", ""))
		if status != 200 {
			t.Fatalf("%d %v", status, body)
		}
		return body
	}
	if got := limits(); got["turn_tool_calls"] != float64(domain.MaxTurnToolCalls) || got["max_session_usd"] != 1.0 || got["limit_usd"] != 1.0 || got["spent_usd"] != 0.0 || got["exhausted"] != false {
		t.Fatalf("%v", got)
	}
	turn("turn-key-one-1234567", "turn.completed")
	if got := limits(); got["spent_usd"] != 1.0 || got["exhausted"] != true || got["requests"] != 1.0 || got["requests_without_cost"] != 0.0 {
		t.Fatalf("%v", got)
	}
	history := turn("turn-key-two-1234567", "operation.failed")
	if kind := history[len(history)-2]; kind.Type != "budget.exhausted" || !strings.Contains(string(kind.Payload), `"limit_usd":1`) {
		t.Fatalf("%v", eventKinds(history))
	}
	if got := limits(); got["requests"] != 1.0 {
		t.Fatalf("a request was sent past the limit: %v", got)
	}
	// The grant is made once, however often its key is replayed.
	for range 2 {
		if status, body := answerOf(t, apiRequest(t, client, "POST", url+"/budget-grants", `{"usd":0.5}`, "grant-key-1234567890")); status != 200 || body["granted_usd"] != 0.5 || body["limit_usd"] != 1.5 || body["exhausted"] != false {
			t.Fatalf("%d %v", status, body)
		}
	}
	audit, err := os.ReadFile(filepath.Join(s.Config.StateDir, "audit", "audit.jsonl"))
	if err != nil || strings.Count(string(audit), `"action":"budget.grant"`) != 1 || !strings.Contains(string(audit), `"usd":0.5`) {
		t.Fatalf("%s %v", audit, err)
	}
	turn("turn-key-three-12345", "turn.completed")

	for _, refused := range []struct {
		body, key, code string
		status          int
	}{
		{`{"usd":1}`, "grant-key-1234567890", "idempotency_conflict", 409},
		{`{"usd":0}`, "grant-key-zero-12345", "invalid_budget", 422},
		{`{"usd":-1}`, "grant-key-minus-1234", "invalid_budget", 422},
		{`{"usd":10001}`, "grant-key-large-1234", "invalid_budget", 422},
		{`{"usd":1}`, "", "invalid_idempotency_key", 400},
	} {
		if status, body := answerOf(t, apiRequest(t, client, "POST", url+"/budget-grants", refused.body, refused.key)); status != refused.status || errorCode(body) != refused.code {
			t.Errorf("%s: %d %v", refused.body, status, body)
		}
	}
	if status, _ := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/sessions/"+strings.Repeat("0", 32)+"/budget-grants", `{"usd":1}`, "grant-key-nobody-123")); status != 404 {
		t.Errorf("granted to no session: %d", status)
	}
	s.deps.Start.Continue.MaxSessionUSD = 0
	if status, body := answerOf(t, apiRequest(t, client, "POST", url+"/budget-grants", `{"usd":1}`, "grant-key-nolimit-12")); status != 409 || errorCode(body) != "invalid_state" {
		t.Errorf("%d %v", status, body)
	}
	if got := limits(); got["max_session_usd"] != nil || got["limit_usd"] != nil || got["exhausted"] != false {
		t.Errorf("without a limit: %v", got)
	}
	for _, p := range s.principals {
		delete(p.Roles, "approver")
	}
	if status, _ := answerOf(t, apiRequest(t, client, "POST", url+"/budget-grants", `{"usd":1}`, "grant-key-client-1234")); status != 403 {
		t.Errorf("a client granted itself a budget: %d", status)
	}
}

func TestServiceLimitsAndSandboxWinOverTheSettingsFile(t *testing.T) {
	file := storage.DefaultUserSettings()
	file.TurnToolCalls, file.MaxSessionUSD = 64, 20
	file.Sandbox = &storage.ExecSandboxSettings{Mode: "auto"}
	cfg := validConfig(t.TempDir())
	if got, err := cfg.Settings(file); err != nil || got.TurnToolCalls != 64 || got.MaxSessionUSD != 20 || got.ExecSandbox().Mode != "auto" {
		t.Fatalf("%+v %v", got, err)
	}
	calls, usd := 16, 0.0
	cfg.TurnToolCalls, cfg.MaxSessionUSD, cfg.Sandbox = &calls, &usd, &storage.ExecSandboxSettings{Mode: "required"}
	if got, err := cfg.Settings(file); err != nil || got.TurnToolCalls != 16 || got.MaxSessionUSD != 0 || got.ExecSandbox().Mode != "required" {
		t.Fatalf("%+v %v", got, err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, spoil := range map[string]func(*Config){
		"calls":   func(c *Config) { n := 7; c.TurnToolCalls = &n },
		"usd":     func(c *Config) { n := -1.0; c.MaxSessionUSD = &n },
		"sandbox": func(c *Config) { c.Sandbox = &storage.ExecSandboxSettings{Mode: "maybe"} },
	} {
		bad := cfg
		spoil(&bad)
		if err := bad.Validate(); err == nil {
			t.Errorf("accepted a bad %s", name)
		}
	}
}

func TestReadinessReportsTheEffectiveSandbox(t *testing.T) {
	off := false
	for _, tc := range []struct {
		settings    storage.ExecSandboxSettings
		unavailable string
		want        SandboxState
	}{
		{storage.ExecSandboxSettings{Mode: "off"}, "", SandboxState{Mode: "off", State: "off", Network: true}},
		{storage.ExecSandboxSettings{Mode: "auto", Network: &off}, "", SandboxState{Mode: "auto", State: "confined"}},
		{storage.ExecSandboxSettings{Mode: "auto", Network: &off}, "no bwrap", SandboxState{Mode: "auto", State: "unconfined", Network: true, Reason: "no bwrap"}},
		{storage.ExecSandboxSettings{Mode: "required"}, "no bwrap", SandboxState{Mode: "required", State: "refused", Network: true, Reason: "no bwrap"}},
	} {
		if got := NewSandboxState(tc.settings, tc.unavailable); got != tc.want {
			t.Errorf("%+v, want %+v", got, tc.want)
		}
	}
	c := newParityClients(t)
	c.s.deps.Sandbox = SandboxState{Mode: "required", State: "refused", Network: true, Reason: "no bwrap"}
	for _, transport := range []string{"http", "grpc", "mcp"} {
		got := c.call(t, transport, "Readiness", `{}`)
		var body struct {
			Sandbox SandboxState `json:"sandbox"`
		}
		if err := json.Unmarshal(got.Body, &body); err != nil || got.StatusCode != 204 || body.Sandbox != c.s.deps.Sandbox {
			t.Errorf("%s: %+v %v", transport, got, err)
		}
	}
}
