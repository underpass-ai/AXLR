package storage

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
)

func limitedSession(t *testing.T) domain.Session {
	t.Helper()
	s, err := domain.NewSession("0123456789abcdef0123456789abcdef", domain.Workspace(t.TempDir()), "local/qwen")
	if err != nil {
		t.Fatal(err)
	}
	policy, err := domain.NewExecutionPolicy(domain.PolicyObserve, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	budget, _ := domain.NewExecutionBudget(900, 20, 60, 0.5)
	if err := s.Inherit(domain.ExecutionLimits{Policy: &policy, Sandbox: &domain.ExecutionSandbox{Profile: domain.SandboxProfileProcess, Egress: domain.SandboxEgressAllowlist, Allow: []string{"api.github.com:443"}}, Budget: &domain.ExecutionAccount{Budget: budget, StartedAt: time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC), Carried: domain.ExecutionSpend{Requests: 7, USD: 0.2}}}); err != nil {
		t.Fatal(err)
	}
	s.ServedLocally("local/qwen")
	return s
}

func checkLimits(t *testing.T, s domain.Session) {
	t.Helper()
	policy, has := s.Policy()
	sandbox, confined := s.Sandbox()
	account, budgeted := s.Budget()
	if !has || policy.Level() != domain.PolicyObserve || !confined || sandbox.Allow[0] != "api.github.com:443" || !budgeted || account.Carried.Requests != 7 {
		t.Fatalf("limits lost: %+v", s.Export())
	}
}

// A session exported under limits comes back under them. Until 25 December
// 2026 the import ran without, and an observing session wrote files. A
// console that would drop them refuses the bundle by its version.
func TestSessionBundleCarriesTheLimits(t *testing.T) {
	s := limitedSession(t)
	data, err := SessionBundles{}.Encode(s, application.SessionBundleMeta{ExportedAt: time.Now()})
	if err != nil || !strings.Contains(string(data), `"version": 2`) {
		t.Fatalf("%v\n%s", err, data)
	}
	back, _, err := SessionBundles{}.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	checkLimits(t, back)
	if back.LocalModel() != "local/qwen" {
		t.Fatalf("local model %q", back.LocalModel())
	}
	broken := strings.Replace(string(data), `"observe"`, `"anything"`, 1)
	if broken == string(data) {
		t.Fatal("the bundle does not name the policy's mode")
	}
	if _, _, err := (SessionBundles{}).Decode([]byte(broken)); err == nil {
		t.Fatal("a policy that cannot be read was dropped")
	}
}

// The store keeps the limits, the local model and the handoff too.
func TestSessionStoreKeepsLimitsLocalModelAndHandoff(t *testing.T) {
	store, err := New(filepath.Join(t.TempDir(), "sessions"))
	if err != nil {
		t.Fatal(err)
	}
	s := limitedSession(t)
	if err := s.SetInstance(domain.SessionInstance{Predecessor: "fedcba9876543210fedcba9876543210", Handoff: "[AXLR] sigue", Continuations: 2}); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	back, err := store.Load(context.Background(), s.ID())
	if err != nil {
		t.Fatal(err)
	}
	checkLimits(t, back)
	if instance, _ := back.Instance(); back.LocalModel() != root.ModelID("local/qwen") || instance.Handoff != "[AXLR] sigue" || instance.Continuations != 2 {
		t.Fatalf("%q %+v", back.LocalModel(), instance)
	}
}

// The registry keeps what a plan's workers run under, and leaves out a plan
// whose limits it cannot read rather than run it without them.
func TestPlanRegistryKeepsTheLimits(t *testing.T) {
	s := limitedSession(t)
	plan := domain.PlanRecord{ID: "p-1", Session: s.ID(), Workspace: "/w", Status: domain.PlanReady, Created: time.Unix(1, 0), Updated: time.Unix(1, 0), Limits: s.Limits(domain.UsageLedger{}, time.Now())}
	entry := fromPlanRecord(plan)
	got, err := toPlanRecord(entry)
	if err != nil || got.Limits.Policy == nil || got.Limits.Policy.Level() != domain.PolicyObserve || got.Limits.Sandbox == nil || got.Limits.Budget == nil || got.Limits.Budget.Carried.Requests != 7 {
		t.Fatalf("%v %+v", err, got.Limits)
	}
	entry.Policy.Policy.Level = "anything"
	if _, err := toPlanRecord(entry); err == nil {
		t.Fatal("a plan without its policy was accepted")
	}
}

// "always_ask": [] turns every destructive rule off and stays written; until
// 25 December 2026 it read as absent, which is every rule.
func TestAnEmptyAlwaysAskIsKept(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	store, err := NewUserSettingsStore(path, DefaultUserSettings())
	if err != nil {
		t.Fatal(err)
	}
	initial := DefaultUserSettings()
	initial.Approvals = &ApprovalPreferences{Autonomous: true, AlwaysAsk: []string{}}
	if err := store.update(context.Background(), func(u *UserSettings) { u.Approvals = initial.Approvals }); err != nil {
		t.Fatal(err)
	}
	settings, err := NewApprovalSettingsInUserSettings(store, filepath.Join(dir, "approvals.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if rules := settings.AlwaysAsk(); rules == nil || len(rules) != 0 {
		t.Fatalf("rules %v", rules)
	}
	if err := settings.SetAutonomous(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if rules := settings.AlwaysAsk(); rules == nil || len(rules) != 0 {
		t.Fatalf("after a rewrite: %v", rules)
	}
	initial.Approvals = nil
	if err := store.update(context.Background(), func(u *UserSettings) { u.Approvals = initial.Approvals }); err != nil {
		t.Fatal(err)
	}
	if rules := settings.AlwaysAsk(); !slices.Equal(rules, domain.DestructiveRules()) {
		t.Fatalf("absent means every rule, got %v", rules)
	}
}

// An empty session leaves no file behind, whatever was kept beside it.
func TestAnEmptySessionLeavesNoFile(t *testing.T) {
	store, dir := openStore(t)
	empty := limitedSession(t)
	must(t, store.Save(context.Background(), empty))
	if _, err := os.Stat(store.executionPath(empty.ID())); err != nil {
		t.Fatal(err)
	}
	must(t, os.WriteFile(store.receiptPath(empty.ID()), []byte("{}\n"), 0o600))
	must(t, store.Close())
	left, err := filepath.Glob(filepath.Join(dir, string(empty.ID())+"*"))
	must(t, err)
	if len(left) != 0 {
		t.Fatalf("left %v", left)
	}
}
