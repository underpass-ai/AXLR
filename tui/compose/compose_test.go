package compose

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/adapters/localmodels"
	"github.com/underpass-ai/AXLR/tui/adapters/storage"
	"github.com/underpass-ai/AXLR/tui/adapters/typesafe"
	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
)

func TestLocalModelsReachTheModelPickerWithoutOpenRouter(t *testing.T) {
	no := false
	setup := NewLocalModels(storage.UserSettings{ContextTokens: 32768, LocalModels: []storage.LocalModel{
		{ID: "local/qwen", Name: "Qwen3.8-27B", URL: "http://127.0.0.1:8080/v1", ContextTokens: 262144},
		{ID: "local/plain", URL: "http://127.0.0.1:8083/v1", ContextTokens: 8192, Tools: &no},
	}}, func(string) string { return "" })
	models, err := application.ListModelsUseCase{Catalog: localmodels.Catalog{Local: setup.Available}}.Execute(context.Background())
	if err != nil || len(models) != 1 || models[0].ID != "local/qwen" || models[0].Name != "Qwen3.8-27B" || models[0].Context != 32768 {
		t.Fatalf("picker models = %+v, %v", models, err)
	}
}

// JevJudge hands the policy to the final check and, through Decisions,
// to the settlement; the default is legacy and an incoherent switch is
// refused.
func TestJevJudgeCarriesThePolicy(t *testing.T) {
	getenv := func(name string) string {
		return map[string]string{"OPENROUTER_API_KEY": "openrouter-never-print", "TYPESAFE_API_KEY": "typesafe-never-print"}[name]
	}
	jev, err := JevJudge(&storage.JevSettings{FinalCheck: true}, getenv)
	judge := jev.Judge
	if err != nil || judge == nil || judge.Decisions.Policy != application.JudgePolicyLegacy || judge.Decisions.Supersede || judge.Decisions.Model != typesafe.OpenRouter.DefaultModel {
		t.Fatalf("default: %+v %v", jev, err)
	}
	jev, err = JevJudge(&storage.JevSettings{FinalCheck: true, Provider: "typesafe", Model: "jev-1.14.0", JudgePolicy: "axlr-v2", V2Supersede: true}, getenv)
	judge = jev.Judge
	if err != nil || judge == nil || judge.Decisions != (application.JudgeDecisions{Policy: application.JudgePolicyAXLRv2, Supersede: true, Model: "jev-1.14.0"}) {
		t.Fatalf("axlr-v2: %+v %v", jev, err)
	}
	var ceremony application.SessionCeremony
	SettleWith(&ceremony, judge)
	if ceremony.Judge != judge.Port || ceremony.Decisions != judge.Decisions {
		t.Fatalf("the settlement did not get the policy: %+v", ceremony.Decisions)
	}
	if jev, err := JevJudge(&storage.JevSettings{JudgePolicy: "axlr-v2"}, getenv); jev.Judge != nil || jev.Notice != "" || err != nil {
		t.Fatalf("a policy turned Jev on: %+v %v", jev, err)
	}
	for _, settings := range []storage.JevSettings{{FinalCheck: true, JudgePolicy: "axlr-v5"}, {FinalCheck: true, V2Supersede: true}, {FinalCheck: true, Provider: "other"}} {
		if _, err := JevJudge(&settings, getenv); err == nil {
			t.Fatalf("%+v accepted", settings)
		}
	}
}

// The provider decides the key, the model and the route; absent is
// OpenRouter. Settings written before jev.provider, with TypeSafe's id,
// still give a judge: the id goes to OpenRouter as written.
func TestJevJudgeFollowsTheProvider(t *testing.T) {
	getenv := func(name string) string {
		return map[string]string{"OPENROUTER_API_KEY": " openrouter-never-print ", "TYPESAFE_API_KEY": "typesafe-never-print"}[name]
	}
	for _, tc := range []struct {
		settings storage.JevSettings
		provider typesafe.Provider
		model    string
		key      string
	}{
		{storage.JevSettings{Tool: true}, typesafe.OpenRouter, "jev-1.14", "openrouter-never-print"},
		{storage.JevSettings{Tool: true, Provider: "openrouter"}, typesafe.OpenRouter, "jev-1.14", "openrouter-never-print"},
		{storage.JevSettings{Tool: true, Provider: "typesafe"}, typesafe.TypeSafe, "jev-1.14.0", "typesafe-never-print"},
		{storage.JevSettings{Tool: true, FinalCheck: true, FinalThreshold: 0.5, Model: "jev-1.13.0", TimeoutMS: 20000}, typesafe.OpenRouter, "jev-1.13.0", "openrouter-never-print"},
	} {
		jev, err := JevJudge(&tc.settings, getenv)
		if err != nil || jev.Judge == nil || jev.Notice != "" || jev.Provider != tc.provider || jev.Model != tc.model || jev.Key != tc.key || jev.Judge.Decisions.Model != tc.model {
			t.Fatalf("%+v: %+v %v", tc.settings, jev, err)
		}
	}
}

// A missing key, or a model Jev cannot be asked for, leaves Jev off with a
// notice and no error: the launch goes on.
func TestJevJudgeWithoutItsKeyLeavesJevOff(t *testing.T) {
	only := func(variable string) func(string) string {
		return func(name string) string {
			if name == variable {
				return "never-print"
			}
			return ""
		}
	}
	for _, tc := range []struct {
		settings storage.JevSettings
		getenv   func(string) string
		want     []string
	}{
		{storage.JevSettings{FinalCheck: true}, only("TYPESAFE_API_KEY"), []string{"Jev is off", "OPENROUTER_API_KEY is not set", `jev.provider to "typesafe"`}},
		{storage.JevSettings{FinalCheck: true, Model: "jev-1.13.0"}, only("TYPESAFE_API_KEY"), []string{"OPENROUTER_API_KEY is not set"}},
		{storage.JevSettings{Tool: true, Provider: "typesafe"}, only("OPENROUTER_API_KEY"), []string{"TYPESAFE_API_KEY is not set", `jev.provider to "openrouter"`}},
		{storage.JevSettings{Tool: true, Model: "jev-latest"}, only("OPENROUTER_API_KEY"), []string{"Jev is off", "pinned version such as jev-1.14"}},
		{storage.JevSettings{Tool: true, Provider: "typesafe", Model: "jev-1.14-latest"}, only("TYPESAFE_API_KEY"), []string{"pinned version such as jev-1.14.0"}},
	} {
		jev, err := JevJudge(&tc.settings, tc.getenv)
		if err != nil || jev.Judge != nil {
			t.Fatalf("%+v: %+v %v", tc.settings, jev, err)
		}
		for _, want := range tc.want {
			if !strings.Contains(jev.Notice, want) || strings.Contains(jev.Notice, "never-print") {
				t.Fatalf("%+v: notice %q lacks %q", tc.settings, jev.Notice, want)
			}
		}
	}
}

func TestCompactProfileFollowsTheSettingAndTheWindow(t *testing.T) {
	windows := localmodels.Windows{Local: map[root.ModelID]domain.ContextWindow{"local/small": 32768, "local/large": 262144}}
	auto := CompactProfile("auto", windows)
	if !auto("local/small") || auto("local/large") || auto("openai/gpt-4o") {
		t.Fatal("auto profile does not follow the window")
	}
	if CompactProfile("standard", windows) != nil || !CompactProfile("compact", windows)("openai/gpt-4o") {
		t.Fatal("explicit profiles ignored")
	}
	capped := CompactProfile("auto", localmodels.Windows{Local: windows.Local, Cap: 65536})
	if !capped("local/large") {
		t.Fatal("the global cap does not make a large model compact")
	}
}

// A successor of a successor is "(3)", not "(2) (2)" (review of 14 October
// 2026).
func TestSuccessorTitlesCount(t *testing.T) {
	for title, want := range map[string]string{"Parser": "Parser (2)", "Parser (2)": "Parser (3)", "Parser (9)": "Parser (10)", "Año (x)": "Año (x) (2)"} {
		if got := successorTitle(title); got != want {
			t.Errorf("successorTitle(%q) = %q, want %q", title, got, want)
		}
	}
}

type memoryStore map[domain.SessionID]domain.Session

func (m memoryStore) Save(_ context.Context, s domain.Session) error        { m[s.ID()] = s; return nil }
func (m memoryStore) List(context.Context) ([]domain.SessionSummary, error) { return nil, nil }
func (m memoryStore) Load(_ context.Context, id domain.SessionID) (domain.Session, error) {
	return m[id], nil
}

// A service session past the cap continues in a session its principal
// owns: until 21 October 2026 the successor had no owner, and the client
// that started the turn was refused it.
func TestSuccessorKeepsModeAndOwner(t *testing.T) {
	store := memoryStore{}
	predecessor, err := domain.NewSession("0123456789abcdef0123456789abcdef", domain.Workspace(t.TempDir()), "test/model")
	if err != nil {
		t.Fatal(err)
	}
	predecessor.SetServiceMetadata("alice", 3, "op")
	if err := predecessor.SetMode(domain.ModeReview); err != nil {
		t.Fatal(err)
	}
	successor, err := Successors{Create: application.CreateSessionUseCase{Store: store}, Store: store}.Continue(context.Background(), predecessor)
	if err != nil {
		t.Fatal(err)
	}
	saved := store[successor.ID()].Export()
	if successor.ID() == predecessor.ID() || saved.Owner != "alice" || saved.Model != "test/model" || store[successor.ID()].Mode() != domain.ModeReview || saved.Instance == nil || saved.Instance.Predecessor != predecessor.ID() {
		t.Fatalf("successor %+v", saved)
	}
}

// A successor runs under its predecessor's policy, require_prefix
// included: past the context cap cargo still runs only behind its wrapper.
func TestSuccessorKeepsRequiredPrefixes(t *testing.T) {
	store := memoryStore{}
	predecessor, err := domain.NewSession("0123456789abcdef0123456789abcdef", domain.Workspace(t.TempDir()), "test/model")
	if err != nil {
		t.Fatal(err)
	}
	rule, err := domain.NewPrefixRule("cargo", []string{"flock", "/l"})
	if err != nil {
		t.Fatal(err)
	}
	policy, err := domain.NewExecutionPolicy(domain.PolicyActWithinPolicy, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if policy, err = policy.WithRequiredPrefixes([]domain.PrefixRule{rule}); err != nil {
		t.Fatal(err)
	}
	if err := predecessor.SetPolicy(policy); err != nil {
		t.Fatal(err)
	}
	successor, err := Successors{Create: application.CreateSessionUseCase{Store: store}, Store: store}.Continue(context.Background(), predecessor)
	if err != nil {
		t.Fatal(err)
	}
	kept, has := store[successor.ID()].Policy()
	if rules := kept.RequiredPrefixes(); !has || len(rules) != 1 || rules[0].Program != "cargo" {
		t.Fatalf("successor policy %+v", kept)
	}
}

// Equip gives the continuation the same tools in both binaries: forged and
// catalog tools only when settings enable them, memory only with KMP.
func TestEquipFollowsSettingsAndMemory(t *testing.T) {
	var bare application.ContinueTurnUseCase
	off := false
	tools, err := Equip(&bare, Equipment{Settings: storage.UserSettings{ForgedTools: &off, MaxSessionUSD: 2, TurnToolCalls: 7}, State: t.TempDir()})
	if err != nil || bare.Forge != nil || bare.Catalog != nil || bare.Publisher != nil || bare.Remember != nil || tools.Catalog != nil {
		t.Fatalf("forged tools off equipped %+v %v", bare, err)
	}
	if bare.MaxSessionUSD != 2 || bare.TurnToolCalls != 7 || bare.Tokens == nil || bare.Successor == nil {
		t.Fatalf("usage or cap missing: %+v", bare)
	}
	var full application.ContinueTurnUseCase
	tools, err = Equip(&full, Equipment{Settings: storage.DefaultUserSettings(), State: t.TempDir(), Memory: true})
	if err != nil || full.Forge == nil || full.Catalog == nil || full.Publisher == nil || full.Remember == nil || full.Recall == nil || tools.Catalog == nil {
		t.Fatalf("defaults not equipped %+v %v", full, err)
	}
}

// Connect builds the client each entry's api names: chat completions by
// default, the native Anthropic and OpenAI Responses clients otherwise; a
// remote entry without its key leaves the others working and answers every
// request with the error that names the variable.
func TestLocalModelsConnectByAPI(t *testing.T) {
	setup := NewLocalModels(storage.UserSettings{LocalModels: []storage.LocalModel{
		{ID: "local/qwen", URL: "http://127.0.0.1:8080/v1", ContextTokens: 65536},
		{ID: "anthropic/sonnet", URL: "https://api.anthropic.com", Model: "claude-sonnet-5-5", API: "anthropic", APIKeyEnv: "ANTHROPIC_API_KEY", ContextTokens: 200000},
		{ID: "openai/gpt", URL: "https://api.openai.com/v1", Model: "gpt-5", API: "responses", APIKeyEnv: "OPENAI_API_KEY", ContextTokens: 400000},
	}}, func(name string) string {
		return map[string]string{"ANTHROPIC_API_KEY": "sk-ant-x", "OPENAI_API_KEY": "sk-proj-x"}[name]
	})
	routes, unavailable, err := setup.Connect(&http.Client{})
	if err != nil || len(unavailable) != 0 {
		t.Fatal(err, unavailable)
	}
	for id, want := range map[root.ModelID]string{"local/qwen": "*openrouter.Client", "anthropic/sonnet": "*anthropic.Client", "openai/gpt": "*openai.Client"} {
		if got := fmt.Sprintf("%T", routes[id].Client); got != want {
			t.Fatalf("%s: %s, want %s", id, got, want)
		}
	}
	if routes["anthropic/sonnet"].Upstream != "claude-sonnet-5-5" || routes["openai/gpt"].Upstream != "gpt-5" || !setup.KeyEnvs["ANTHROPIC_API_KEY"] || len(setup.Secrets) != 2 {
		t.Fatalf("routes %+v keys %+v", routes, setup.KeyEnvs)
	}
	missing := NewLocalModels(storage.UserSettings{LocalModels: []storage.LocalModel{
		{ID: "local/qwen", URL: "http://127.0.0.1:8080/v1", ContextTokens: 65536},
		{ID: "anthropic/sonnet", URL: "https://api.anthropic.com", API: "anthropic", APIKeyEnv: "ANTHROPIC_API_KEY", ContextTokens: 200000},
	}}, func(string) string { return "" })
	routes, unavailable, err = missing.Connect(&http.Client{})
	if err != nil || len(unavailable) != 1 || !strings.Contains(unavailable[0].Error(), "set ANTHROPIC_API_KEY") {
		t.Fatalf("missing key: %v %v", err, unavailable)
	}
	if got := fmt.Sprintf("%T", routes["local/qwen"].Client); got != "*openrouter.Client" {
		t.Fatalf("the model with no key took the other one down: %s", got)
	}
	if _, err := routes["anthropic/sonnet"].Client.Complete(context.Background(), root.CompletionRequest{}); err == nil || !strings.Contains(err.Error(), "set ANTHROPIC_API_KEY") {
		t.Fatalf("request to the model with no key: %v", err)
	}
	if _, err := routes["anthropic/sonnet"].Client.Stream(context.Background(), root.CompletionRequest{}, nil); err == nil || !strings.Contains(err.Error(), "set ANTHROPIC_API_KEY") {
		t.Fatalf("stream to the model with no key: %v", err)
	}
	if !missing.KeyEnvs["ANTHROPIC_API_KEY"] {
		t.Fatal("a variable with no value must still be refused to plugins")
	}
	plain := NewLocalModels(storage.UserSettings{LocalModels: []storage.LocalModel{
		{ID: "local/far", URL: "http://10.1.2.3:8000/v1", ContextTokens: 65536},
	}}, func(string) string { return "" })
	if _, _, err := plain.Connect(&http.Client{}); err == nil {
		t.Fatal("a remote server over http must still refuse the launch")
	}
}

// Each entry's reply limit reserves its window and reaches its server; the
// global context_tokens cap and the window the server serves still lower
// the prompt, and a remote model keeps its prompt budget.
func TestLocalModelsReserveTheirReplyLimit(t *testing.T) {
	entry := storage.LocalModel{ID: "local/big", URL: "http://127.0.0.1:8080/v1", ContextTokens: 1 << 20, MaxOutputTokens: 16384, ContextMarginTokens: 8192}
	none := func(string) string { return "" }
	setup := NewLocalModels(storage.UserSettings{LocalModels: []storage.LocalModel{entry}}, none)
	if got := setup.Windows.ContextCap("local/big"); got != 1_024_000 {
		t.Fatalf("cap %d", got)
	}
	if got := setup.Windows.ContextCap("openai/gpt"); got != domain.DefaultPromptTokens {
		t.Fatalf("remote cap %d", got)
	}
	setup.Windows.ObserveServedWindow("local/big", 131072)
	if got := setup.Windows.ContextCap("local/big"); got != 106_496 || setup.Windows.ServedContextCap("local/big", 131072) != got {
		t.Fatalf("cap in the served window %d", got)
	}
	capped := NewLocalModels(storage.UserSettings{ContextTokens: 65536, LocalModels: []storage.LocalModel{entry}}, none)
	if got := capped.Windows.ContextCap("local/big"); got != 40_960 {
		t.Fatalf("cap under context_tokens %d", got)
	}
	for api, field := range map[string]string{storage.APIChat: `"max_tokens":16384`, storage.APIAnthropic: `"max_tokens":16384`, storage.APIResponses: `"max_output_tokens":16384`} {
		entry.API = api
		var sent []byte
		routes, _, err := NewLocalModels(storage.UserSettings{LocalModels: []storage.LocalModel{entry}}, none).Connect(&http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			sent, _ = io.ReadAll(r.Body)
			return nil, errors.New("offline")
		})})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = routes["local/big"].Client.Complete(context.Background(), root.CompletionRequest{Model: "m", Messages: []root.Message{{Role: root.RoleUser, Content: "Hi"}}})
		if !strings.Contains(string(sent), field) {
			t.Errorf("%s sent %s", api, sent)
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type memoryUsage map[domain.SessionID]domain.UsageLedger

func (m memoryUsage) LoadUsage(_ context.Context, id domain.SessionID) (domain.UsageLedger, error) {
	return m[id], nil
}
func (m memoryUsage) UpdateUsage(_ context.Context, id domain.SessionID, update func(*domain.UsageLedger)) (domain.UsageLedger, error) {
	ledger := m[id]
	update(&ledger)
	m[id] = ledger
	return ledger, nil
}

// A successor is the same execution: it carries the predecessor's policy,
// its correlation and its budget with what the execution spent so far,
// so a limit counts across the sessions the execution spans.
func TestSuccessorCarriesTheExecution(t *testing.T) {
	store := memoryStore{}
	predecessor, err := domain.NewSession("0123456789abcdef0123456789abcdef", domain.Workspace(t.TempDir()), "test/model")
	if err != nil {
		t.Fatal(err)
	}
	policy, _ := domain.NewExecutionPolicy(domain.PolicyObserve, []domain.PolicyRule{{Name: "local_read"}}, nil)
	if err := predecessor.SetPolicy(policy); err != nil {
		t.Fatal(err)
	}
	correlation := domain.ExecutionCorrelation{BotID: "bot", TaskID: "task-1", ExecutionID: "exec-1", TraceID: "trace-1"}
	if err := predecessor.SetCorrelation(correlation); err != nil {
		t.Fatal(err)
	}
	if err := predecessor.SetSandbox(domain.ExecutionSandbox{Profile: domain.SandboxProfileProcess, Egress: domain.SandboxEgressAllowlist, Allow: []string{"api.github.com:443"}}); err != nil {
		t.Fatal(err)
	}
	budget, _ := domain.NewExecutionBudget(900, 20, 60, 0.5)
	started := time.Date(2026, 10, 24, 10, 0, 0, 0, time.UTC)
	if err := predecessor.SetBudget(budget, started, domain.UsageLedger{Requests: 1, Cost: 0.01}); err != nil {
		t.Fatal(err)
	}
	usage := memoryUsage{predecessor.ID(): {Requests: 5, Cost: 0.21}}
	schema, _ := root.NewJSONObject([]byte(`{"type":"object"}`))
	read, _ := domain.NewLocalToolIdentity("read")
	tools := []domain.AvailableTool{{Definition: root.ToolDefinition{Name: "local_read", Parameters: schema}, Identity: read}}
	if err := predecessor.BeginTurn("go", tools); err != nil {
		t.Fatal(err)
	}
	args, _ := root.NewJSONObject([]byte(`{}`))
	if err := predecessor.CompleteAssistant(root.CompletionResult{Message: root.Message{Role: root.RoleAssistant, ToolCalls: []root.ToolCall{{ID: "r1", Name: "local_read", Arguments: args}, {ID: "r2", Name: "local_read", Arguments: args}}}}); err != nil {
		t.Fatal(err)
	}
	if err := predecessor.RecordToolOutcome("r1", domain.DecisionAutoApprove, domain.ToolOutcome{Content: "x"}); err != nil {
		t.Fatal(err)
	}
	if err := predecessor.RecordToolOutcome("r2", domain.DecisionDeny, domain.ToolOutcome{Content: "no", IsError: true}); err != nil {
		t.Fatal(err)
	}
	successor, err := Successors{Create: application.CreateSessionUseCase{Store: store}, Store: store, Usage: usage}.Continue(context.Background(), predecessor)
	if err != nil {
		t.Fatal(err)
	}
	saved := store[successor.ID()]
	if kept, has := saved.Policy(); !has || kept.Level() != domain.PolicyObserve || len(kept.Allow()) != 1 {
		t.Fatalf("policy %+v %v", kept, has)
	}
	if kept, has := saved.Correlation(); !has || kept != correlation {
		t.Fatalf("correlation %+v %v", kept, has)
	}
	if kept, has := saved.Sandbox(); !has || kept.Profile != domain.SandboxProfileProcess || len(kept.Allow) != 1 {
		t.Fatalf("sandbox %+v %v", kept, has)
	}
	account, has := saved.Budget()
	if !has || account.Budget != budget || !account.StartedAt.Equal(started) || account.Carried.Requests != 4 || account.Carried.ToolCalls != 1 || account.Carried.USD < 0.199 || account.Carried.USD > 0.201 || account.Base != (domain.ExecutionSpend{}) {
		t.Fatalf("budget %+v %v", account, has)
	}
	// Without a ledger the successor still carries the predecessor's calls.
	bare, err := Successors{Create: application.CreateSessionUseCase{Store: store}, Store: store}.Continue(context.Background(), predecessor)
	if err != nil {
		t.Fatal(err)
	}
	if account, has := store[bare.ID()].Budget(); !has || account.Carried.Requests != 0 || account.Carried.ToolCalls != 1 {
		t.Fatalf("budget without a ledger %+v %v", account, has)
	}
}
