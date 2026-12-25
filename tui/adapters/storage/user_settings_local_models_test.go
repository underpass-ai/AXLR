package storage

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/underpass-ai/AXLR/tui/domain"
)

func TestUserSettingsLoadLocalModelsAndKeepThemWhenSelectorsSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	data := `{"model":"local/qwen","context_tokens":65536,"local_models":[
	 {"id":"local/qwen","name":"Qwen3.8-27B","url":"http://127.0.0.1:8080/v1/","context_tokens":65536},
	 {"id":"local/gemma","url":"http://127.0.0.1:8082/v1","model":"gemma-4-31b","context_tokens":32768,"tools":false,"stream_idle_seconds":30,"stream_max_minutes":5}]}`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	store, _ := NewUserSettingsStore(path, DefaultUserSettings())
	got, err := store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.ContextTokens != 65536 || len(got.LocalModels) != 2 {
		t.Fatalf("settings = %+v", got)
	}
	qwen, gemma := got.LocalModels[0], got.LocalModels[1]
	if qwen.ChatCompletionsURL() != "http://127.0.0.1:8080/v1/chat/completions" || qwen.UpstreamModel() != "local/qwen" || !qwen.SupportsTools() || qwen.StreamIdle() != 10*time.Minute || qwen.StreamMax() != time.Hour {
		t.Fatalf("qwen = %+v", qwen)
	}
	if gemma.UpstreamModel() != "gemma-4-31b" || gemma.SupportsTools() || gemma.StreamIdle() != 30*time.Second || gemma.StreamMax() != 5*time.Minute {
		t.Fatalf("gemma = %+v", gemma)
	}
	if err := store.ModelPreference().Save(context.Background(), "local/gemma"); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"local_models"`, `"gemma-4-31b"`, `"context_tokens": 65536`, `"model": "local/gemma"`} {
		if !strings.Contains(string(saved), want) {
			t.Fatalf("saved settings lost %s: %s", want, saved)
		}
	}
}

func TestUserSettingsRejectInvalidLocalModels(t *testing.T) {
	for name, local := range map[string]string{
		"missing window":  `{"id":"local/a","url":"http://127.0.0.1:8080/v1"}`,
		"tiny window":     `{"id":"local/a","url":"http://127.0.0.1:8080/v1","context_tokens":1024}`,
		"relative url":    `{"id":"local/a","url":"127.0.0.1:8080/v1","context_tokens":8192}`,
		"url with query":  `{"id":"local/a","url":"http://127.0.0.1:8080/v1?k=1","context_tokens":8192}`,
		"url credentials": `{"id":"local/a","url":"http://u:p@127.0.0.1:8080/v1","context_tokens":8192}`,
		"bad key env":     `{"id":"local/a","url":"http://127.0.0.1:8080/v1","context_tokens":8192,"api_key_env":"MY-KEY"}`,
		"empty id":        `{"id":"","url":"http://127.0.0.1:8080/v1","context_tokens":8192}`,
		"idle too long":   `{"id":"local/a","url":"http://127.0.0.1:8080/v1","context_tokens":8192,"stream_idle_seconds":4000}`,
		"unknown effort":  `{"id":"local/a","url":"http://127.0.0.1:8080/v1","api":"responses","context_tokens":8192,"effort":"huge"}`,
		"effort on chat":  `{"id":"local/a","url":"http://127.0.0.1:8080/v1","context_tokens":8192,"effort":"high"}`,
		"effort, no mind": `{"id":"local/a","url":"http://127.0.0.1:8080/v1","api":"responses","context_tokens":8192,"effort":"high","thinking":false}`,
		"duplicate":       `{"id":"local/a","url":"http://127.0.0.1:8080/v1","context_tokens":8192},{"id":"local/a","url":"http://127.0.0.1:8081/v1","context_tokens":8192}`,
	} {
		path := filepath.Join(t.TempDir(), "settings.json")
		if err := os.WriteFile(path, []byte(`{"local_models":[`+local+`]}`), 0600); err != nil {
			t.Fatal(err)
		}
		store, _ := NewUserSettingsStore(path, DefaultUserSettings())
		if _, err := store.Load(context.Background()); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	for _, cap := range []string{"100", "-1"} {
		path := filepath.Join(t.TempDir(), "settings.json")
		if err := os.WriteFile(path, []byte(`{"context_tokens":`+cap+`}`), 0600); err != nil {
			t.Fatal(err)
		}
		store, _ := NewUserSettingsStore(path, DefaultUserSettings())
		if _, err := store.Load(context.Background()); err == nil {
			t.Errorf("context_tokens %s accepted", cap)
		}
	}
}

func TestUserSettingsJevSection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"jev":{"tool":true,"final_check":false,"final_threshold":0.6,"timeout_ms":30000}}`), 0600); err != nil {
		t.Fatal(err)
	}
	store, _ := NewUserSettingsStore(path, DefaultUserSettings())
	got, err := store.Load(context.Background())
	if err != nil || !got.Jev.Enabled() || !got.Jev.Tool || got.Jev.FinalThreshold != 0.6 || got.Jev.TimeoutMS != 30000 {
		t.Fatalf("jev = %+v, %v", got.Jev, err)
	}
	if (&JevSettings{}).Enabled() || (*JevSettings)(nil).Enabled() {
		t.Fatal("Jev enabled without a switch")
	}
	for _, jev := range []string{`{"final_threshold":1}`, `{"final_threshold":-0.1}`, `{"timeout_ms":10}`, `{"judge_policy":"axlr-v5"}`, `{"judge_policy":"V2"}`, `{"v2_supersede":true}`, `{"judge_policy":"legacy","v2_supersede":true}`, `{"provider":"anthropic"}`, `{"provider":"OpenRouter"}`, `{"provider":7}`} {
		if err := os.WriteFile(path, []byte(`{"jev":`+jev+`}`), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Load(context.Background()); err == nil {
			t.Errorf("jev %s accepted", jev)
		}
	}
}

// judge_policy and v2_supersede are opt-in: settings without them keep
// the legacy questions, and choosing a policy turns no switch on.
func TestUserSettingsJevPolicy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	store, _ := NewUserSettingsStore(path, DefaultUserSettings())
	for raw, want := range map[string]JevSettings{
		`{"jev":{"tool":true,"final_check":true}}`:                                                {Tool: true, FinalCheck: true},
		`{"jev":{"final_check":true,"judge_policy":"legacy"}}`:                                    {FinalCheck: true, JudgePolicy: "legacy"},
		`{"jev":{"final_check":true,"judge_policy":"axlr-v2"}}`:                                   {FinalCheck: true, JudgePolicy: "axlr-v2"},
		`{"jev":{"final_check":true,"judge_policy":"axlr-v2","v2_supersede":true}}`:               {FinalCheck: true, JudgePolicy: "axlr-v2", V2Supersede: true},
		`{"jev":{"tool":false,"final_check":false,"judge_policy":"axlr-v2","v2_supersede":true}}`: {JudgePolicy: "axlr-v2", V2Supersede: true},
	} {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := store.Load(context.Background())
		if err != nil || *got.Jev != want {
			t.Fatalf("%s: %+v %v", raw, got.Jev, err)
		}
		if got.Jev.Enabled() != (want.Tool || want.FinalCheck) {
			t.Fatalf("%s: a policy changed whether Jev is on", raw)
		}
	}
	settings := UserSettings{}
	CompleteDefaults(&settings, true, "")
	if settings.Jev.JudgePolicy != "" || settings.Jev.V2Supersede {
		t.Fatalf("defaults moved to a policy: %+v", settings.Jev)
	}
}

// jev.provider is openrouter or typesafe; absent is openrouter. A file
// written before the field existed, with TypeSafe's id, still loads, and
// its model is kept as written.
func TestUserSettingsJevProvider(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	store, _ := NewUserSettingsStore(path, DefaultUserSettings())
	for raw, want := range map[string]JevSettings{
		`{"jev":{"tool":true,"final_check":true,"final_threshold":0.5,"model":"jev-1.13.0","timeout_ms":20000}}`: {Tool: true, FinalCheck: true, FinalThreshold: 0.5, Model: "jev-1.13.0", TimeoutMS: 20000},
		`{"jev":{"final_check":true,"provider":"openrouter","model":"jev-1.14"}}`:                                {FinalCheck: true, Provider: "openrouter", Model: "jev-1.14"},
		`{"jev":{"final_check":true,"provider":"typesafe","model":"jev-1.14.0"}}`:                                {FinalCheck: true, Provider: "typesafe", Model: "jev-1.14.0"},
		`{"jev":{"final_check":true,"provider":""}}`:                                                             {FinalCheck: true},
	} {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := store.Load(context.Background())
		if err != nil || *got.Jev != want {
			t.Fatalf("%s: %+v %v", raw, got.Jev, err)
		}
	}
}

// Setup writes provider and model together: a new section names the
// provider whose key it found with that provider's default; an OpenRouter
// key turns on no section someone turned off; a TypeSafe key alone names
// TypeSafe on a section written without a provider.
func TestCompleteDefaultsWritesTheProviderWithItsModel(t *testing.T) {
	for provider, want := range map[string]JevSettings{
		"":           {Tool: true, FinalCheck: true, FinalThreshold: 0.5, Provider: "openrouter", Model: "jev-1.14", TimeoutMS: 20000},
		"openrouter": {Tool: true, FinalCheck: true, FinalThreshold: 0.5, Provider: "openrouter", Model: "jev-1.14", TimeoutMS: 20000},
		"typesafe":   {Tool: true, FinalCheck: true, FinalThreshold: 0.5, Provider: "typesafe", Model: "jev-1.14.0", TimeoutMS: 20000},
		"bogus":      {FinalThreshold: 0.5, Provider: "openrouter", Model: "jev-1.14", TimeoutMS: 20000},
	} {
		settings := UserSettings{}
		CompleteDefaults(&settings, true, provider)
		if *settings.Jev != want {
			t.Errorf("%q: %+v", provider, settings.Jev)
		}
	}
	off := UserSettings{}
	CompleteDefaults(&off, false, "")
	if off.Jev.Enabled() || off.Jev.Provider != "openrouter" || off.Jev.Model != "jev-1.14" {
		t.Fatalf("no key: %+v", off.Jev)
	}
	turnedOff := UserSettings{Jev: &JevSettings{Model: "jev-1.13.0"}}
	CompleteDefaults(&turnedOff, true, "openrouter")
	if turnedOff.Jev.Enabled() || turnedOff.Jev.Provider != "" || turnedOff.Jev.Model != "jev-1.13.0" {
		t.Fatalf("an OpenRouter key changed a section: %+v", turnedOff.Jev)
	}
	CompleteDefaults(&turnedOff, true, "typesafe")
	if !turnedOff.Jev.Tool || !turnedOff.Jev.FinalCheck || turnedOff.Jev.Provider != "typesafe" || turnedOff.Jev.Model != "jev-1.13.0" {
		t.Fatalf("a TypeSafe key: %+v", turnedOff.Jev)
	}
	onWithoutProvider := UserSettings{Jev: &JevSettings{FinalCheck: true, Model: "jev-1.13.0"}}
	CompleteDefaults(&onWithoutProvider, true, "typesafe")
	if onWithoutProvider.Jev.Provider != "typesafe" || onWithoutProvider.Jev.Tool || onWithoutProvider.Jev.Model != "jev-1.13.0" {
		t.Fatalf("an old section that was on: %+v", onWithoutProvider.Jev)
	}
	chosen := UserSettings{Jev: &JevSettings{Provider: "openrouter"}}
	CompleteDefaults(&chosen, true, "typesafe")
	if chosen.Jev.Enabled() || chosen.Jev.Provider != "openrouter" {
		t.Fatalf("a chosen provider was replaced: %+v", chosen.Jev)
	}
}

func TestUserSettingsCeremonyProfile(t *testing.T) {
	if (UserSettings{}).CeremonyProfile() != "auto" {
		t.Fatal("default profile is not auto")
	}
	path := filepath.Join(t.TempDir(), "settings.json")
	store, _ := NewUserSettingsStore(path, DefaultUserSettings())
	for profile, valid := range map[string]bool{"auto": true, "standard": true, "compact": true, "tiny": false} {
		if err := os.WriteFile(path, []byte(`{"ceremonies":{"profile":"`+profile+`"}}`), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := store.Load(context.Background())
		if (err == nil) != valid || (valid && got.CeremonyProfile() != profile) {
			t.Errorf("profile %s: %v %v", profile, got.Ceremonies, err)
		}
	}
}

func TestPromptTokensValidation(t *testing.T) {
	for _, tc := range []struct {
		tokens int
		ok     bool
	}{{0, true}, {domain.MinimumPromptTokens, true}, {64000, true}, {domain.MinimumPromptTokens - 1, false}, {maxContextTokens + 1, false}} {
		settings := DefaultUserSettings()
		settings.PromptTokens = tc.tokens
		err := settings.Validate()
		if (err == nil) != tc.ok {
			t.Fatalf("prompt_tokens %d: err=%v", tc.tokens, err)
		}
	}
}

// api chooses the protocol and the endpoint the console posts to; an
// unknown value is refused.
func TestLocalModelAPIChoosesTheProtocolAndEndpoint(t *testing.T) {
	for _, tc := range []struct {
		api, url, endpoint, protocol string
	}{
		{"", "http://127.0.0.1:8080/v1", "http://127.0.0.1:8080/v1/chat/completions", APIChat},
		{"chat", "http://127.0.0.1:8080/v1/", "http://127.0.0.1:8080/v1/chat/completions", APIChat},
		{"anthropic", "https://api.anthropic.com", "https://api.anthropic.com/v1/messages", APIAnthropic},
		{"anthropic", "https://api.anthropic.com/v1/", "https://api.anthropic.com/v1/messages", APIAnthropic},
		{"anthropic", "https://proxy.example.com/claude", "https://proxy.example.com/claude/v1/messages", APIAnthropic},
		{"responses", "https://api.openai.com/v1", "https://api.openai.com/v1/responses", APIResponses},
	} {
		local := LocalModel{ID: "x", URL: tc.url, API: tc.api, ContextTokens: 8192}
		if local.Protocol() != tc.protocol || local.EndpointURL() != tc.endpoint {
			t.Fatalf("api %q url %q: protocol %q endpoint %q", tc.api, tc.url, local.Protocol(), local.EndpointURL())
		}
	}
	path := filepath.Join(t.TempDir(), "settings.json")
	data := `{"local_models":[
	 {"id":"anthropic/sonnet","url":"https://api.anthropic.com","model":"claude-sonnet-5-5","api":"anthropic","api_key_env":"ANTHROPIC_API_KEY","context_tokens":200000},
	 {"id":"openai/gpt","url":"https://api.openai.com/v1","model":"gpt-5","api":"responses","api_key_env":"OPENAI_API_KEY","context_tokens":400000}]}`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	store, _ := NewUserSettingsStore(path, DefaultUserSettings())
	got, err := store.Load(context.Background())
	if err != nil || len(got.LocalModels) != 2 || got.LocalModels[0].API != "anthropic" || got.LocalModels[1].EndpointURL() != "https://api.openai.com/v1/responses" {
		t.Fatalf("settings = %+v, %v", got, err)
	}
	if err := os.WriteFile(path, []byte(`{"local_models":[{"id":"x","url":"http://127.0.0.1:8080/v1","api":"grpc","context_tokens":8192}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(context.Background()); err == nil || !strings.Contains(err.Error(), "api must be chat, anthropic or responses") {
		t.Fatalf("unknown api: %v", err)
	}
}

// effort is kept for a responses entry, so two entries can name one model
// with different efforts.
func TestLocalModelEffort(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	raw := `{"local_models":[
	 {"id":"codex/sol","url":"http://127.0.0.1:8790/v1","model":"gpt-6.1-sol","api":"responses","context_tokens":272000},
	 {"id":"codex/sol-high","url":"http://127.0.0.1:8790/v1","model":"gpt-6.1-sol","api":"responses","context_tokens":272000,"effort":"high"}]}`
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	store, _ := NewUserSettingsStore(path, DefaultUserSettings())
	got, err := store.Load(context.Background())
	if err != nil || len(got.LocalModels) != 2 || got.LocalModels[0].Effort != "" || got.LocalModels[1].Effort != "high" {
		t.Fatalf("settings %+v, %v", got.LocalModels, err)
	}
	for name, local := range map[string]string{
		"unknown":      `"api":"responses","effort":"huge"`,
		"chat":         `"effort":"high"`,
		"thinking off": `"api":"responses","effort":"high","thinking":false`,
	} {
		if err := os.WriteFile(path, []byte(`{"local_models":[{"id":"x","url":"http://127.0.0.1:8080/v1","context_tokens":8192,`+local+`}]}`), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Load(context.Background()); err == nil || !strings.Contains(err.Error(), "effort") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// max_output_tokens and its margin (issue #323) are read, and refused when
// they would leave no room for the prompt.
func TestLocalModelOutputReserve(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	store, err := NewUserSettingsStore(path, DefaultUserSettings())
	if err != nil {
		t.Fatal(err)
	}
	load := func(local string) (UserSettings, error) {
		if err := os.WriteFile(path, []byte(`{"local_models":[{"id":"x","url":"http://127.0.0.1:8080/v1","context_tokens":32768`+local+`}]}`), 0600); err != nil {
			t.Fatal(err)
		}
		return store.Load(context.Background())
	}
	for local, want := range map[string]int{
		"":                          24576,
		`,"max_output_tokens":4096`: 28160,
		`,"max_output_tokens":4096,"context_margin_tokens":1024`: 27648,
	} {
		settings, err := load(local)
		if err != nil {
			t.Fatalf("%s: %v", local, err)
		}
		reserve, err := settings.LocalModels[0].OutputReserve()
		if got := reserve.PromptCap(32768); err != nil || got != want {
			t.Errorf("%s: cap %d, %v; want %d", local, got, err, want)
		}
	}
	for local, want := range map[string]string{
		`,"max_output_tokens":100`:                                "max_output_tokens must be at least 256",
		`,"max_output_tokens":-1`:                                 "max_output_tokens must be at least 256",
		`,"max_output_tokens":30000`:                              "must leave a quarter of context_tokens",
		`,"context_margin_tokens":1024`:                           "needs max_output_tokens",
		`,"max_output_tokens":4096,"context_margin_tokens":-1`:    "context_margin_tokens must be positive",
		`,"max_output_tokens":4096,"context_margin_tokens":24576`: "must leave a quarter of context_tokens",
	} {
		if _, err := load(local); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", local, err)
		}
	}
}
