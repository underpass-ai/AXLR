package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/adapters/storage"
	"github.com/underpass-ai/AXLR/tui/adapters/terminal"
	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/compose"
)

func writeSettings(t *testing.T, env map[string]string, data string) {
	t.Helper()
	path := filepath.Join(env["HOME"], ".config", "axlr", "settings.json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestRunStartsWithLocalModelsAndNoOpenRouterKey(t *testing.T) {
	env := cliEnv(t)
	delete(env, "OPENROUTER_API_KEY")
	writeSettings(t, env, `{"model":"local/qwen","local_models":[{"id":"local/qwen","url":"http://127.0.0.1:8080/v1","context_tokens":65536}]}`)
	var output bytes.Buffer
	called := false
	code := run(context.Background(), []string{"--root", t.TempDir()}, func(k string) string { return env[k] }, func(model tea.Model) error {
		called = true
		if app := model.(terminal.AppModel); app.Header.State.Model != "local/qwen" {
			t.Fatalf("model = %q", app.Header.State.Model)
		}
		return nil
	}, &output)
	if code != 0 || !called {
		t.Fatalf("code=%d called=%v output=%s", code, called, &output)
	}
}

func TestRunShowsLocalInputBudgetInFooter(t *testing.T) {
	env := cliEnv(t)
	delete(env, "OPENROUTER_API_KEY")
	writeSettings(t, env, `{"model":"local/qwen","local_models":[{"id":"local/qwen","url":"http://127.0.0.1:8080/v1","context_tokens":16384}]}`)
	var output bytes.Buffer
	code := run(context.Background(), []string{"--root", t.TempDir()}, func(k string) string { return env[k] }, func(model tea.Model) error {
		model, _ = model.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
		model, _ = model.Update(application.Event{Kind: application.EventUsage, Usage: &root.TokenUsage{PromptTokens: 9416}})
		if shown := model.View().Content; !strings.Contains(shown, "9.4k/12k tok") {
			t.Fatalf("footer did not show the local input cap: %q", shown)
		}
		return nil
	}, &output)
	if code != 0 {
		t.Fatalf("code=%d output=%s", code, &output)
	}
}

func TestRunRefusesLocalModelSetupErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		settings string
		args     []string
		want     string
	}{
		"remote server over http": {
			settings: `{"local_models":[{"id":"local/far","url":"http://10.1.2.3:8000/v1","context_tokens":65536}]}`,
			want:     "https",
		},
		"local key passed to a plugin": {
			settings: `{"local_models":[{"id":"local/qwen","url":"http://127.0.0.1:8080/v1","api_key_env":"QWEN_KEY","context_tokens":65536}]}`,
			args:     []string{"--plugin-env-from", "tool:TOKEN=QWEN_KEY"},
			want:     "QWEN_KEY cannot be passed to plugins",
		},
	} {
		t.Run(name, func(t *testing.T) {
			env := cliEnv(t)
			delete(env, "OPENROUTER_API_KEY")
			env["QWEN_KEY"] = "qwen-secret-never-print"
			writeSettings(t, env, tc.settings)
			var output bytes.Buffer
			called := false
			code := run(context.Background(), append([]string{"--root", t.TempDir()}, tc.args...), func(k string) string { return env[k] }, func(tea.Model) error { called = true; return nil }, &output)
			if code == 0 || called || !strings.Contains(output.String(), tc.want) || strings.Contains(output.String(), "qwen-secret-never-print") {
				t.Fatalf("code=%d called=%v output=%s", code, called, &output)
			}
		})
	}
}

// Jev takes its provider's key; without it Jev stays off, the launch says
// why and the console starts all the same.
func TestRunJevNeedsItsKeyOnlyWhenEnabled(t *testing.T) {
	launch := func(t *testing.T, env map[string]string) string {
		t.Helper()
		var output bytes.Buffer
		called := false
		if code := run(context.Background(), []string{"--root", t.TempDir(), "--model", "test/model"}, func(k string) string { return env[k] }, func(tea.Model) error { called = true; return nil }, &output); code != 0 || !called {
			t.Fatalf("code=%d called=%v output=%s", code, called, &output)
		}
		if strings.Contains(output.String(), "never-print") {
			t.Fatalf("a key was printed: %s", &output)
		}
		return output.String()
	}
	env := cliEnv(t)
	writeSettings(t, env, `{"jev":{"tool":false,"final_check":false}}`)
	if output := launch(t, env); strings.Contains(output, "Jev enabled") || strings.Contains(output, "Jev is off") {
		t.Fatalf("Jev off: %s", output)
	}
	// Absent provider: OpenRouter, with the models' key.
	writeSettings(t, env, `{"jev":{"final_check":true}}`)
	if output := launch(t, env); !strings.Contains(output, "Jev enabled (jev-1.14, OPENROUTER_API_KEY): questions and final answers are sent to TypeSafe through OpenRouter") {
		t.Fatalf("Jev through OpenRouter: %s", output)
	}
	// A file from before jev.provider: its model goes to OpenRouter as written.
	writeSettings(t, env, `{"jev":{"tool":true,"final_check":true,"final_threshold":0.5,"model":"jev-1.13.0","timeout_ms":20000}}`)
	if output := launch(t, env); !strings.Contains(output, "Jev enabled (jev-1.13.0, OPENROUTER_API_KEY)") {
		t.Fatalf("old settings: %s", output)
	}
	writeSettings(t, env, `{"jev":{"final_check":true,"provider":"typesafe"}}`)
	if output := launch(t, env); !strings.Contains(output, "Jev is off: no API key for Jev: TYPESAFE_API_KEY is not set") || strings.Contains(output, "Jev enabled") {
		t.Fatalf("TypeSafe without its key: %s", output)
	}
	env["TYPESAFE_API_KEY"] = "typesafe-never-print"
	if output := launch(t, env); !strings.Contains(output, "Jev enabled (jev-1.14.0, TYPESAFE_API_KEY): questions and final answers are sent to TypeSafe\n") {
		t.Fatalf("TypeSafe: %s", output)
	}
	writeSettings(t, env, `{"jev":{"final_check":true,"model":"jev-latest"}}`)
	if output := launch(t, env); !strings.Contains(output, "Jev is off: jev.model must be a pinned version such as jev-1.14") {
		t.Fatalf("an alias: %s", output)
	}
}

// Through OpenRouter Jev takes the key the setup saved when the variable
// is not set, as the models do; without either, Jev is off and the
// console starts on a local model.
func TestRunJevThroughOpenRouterUsesTheSavedKey(t *testing.T) {
	env := cliEnv(t)
	delete(env, "OPENROUTER_API_KEY")
	env["TYPESAFE_API_KEY"] = "typesafe-never-print"
	local := `"model":"local/qwen","local_models":[{"id":"local/qwen","url":"http://127.0.0.1:8080/v1","context_tokens":65536}]`
	writeSettings(t, env, `{`+local+`,"jev":{"final_check":true}}`)
	var output bytes.Buffer
	called := false
	if code := run(context.Background(), []string{"--root", t.TempDir()}, func(k string) string { return env[k] }, func(tea.Model) error { called = true; return nil }, &output); code != 0 || !called {
		t.Fatalf("code=%d called=%v output=%s", code, called, &output)
	}
	if !strings.Contains(output.String(), `Jev is off: no API key for Jev: OPENROUTER_API_KEY is not set (set it, or set jev.provider to "typesafe" to use TYPESAFE_API_KEY)`) {
		t.Fatalf("no OpenRouter key: %s", &output)
	}
	path := filepath.Join(env["HOME"], ".config", "axlr", "credentials.json")
	if err := (storage.CredentialsStore{Path: path}).SaveOpenRouterKey(context.Background(), "sk-or-saved-never-print"); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	if code := run(context.Background(), []string{"--root", t.TempDir()}, func(k string) string { return env[k] }, func(tea.Model) error { return nil }, &output); code != 0 || !strings.Contains(output.String(), "Jev enabled (jev-1.14, OPENROUTER_API_KEY)") || strings.Contains(output.String(), "never-print") {
		t.Fatalf("saved key: code=%d output=%s", code, &output)
	}
}

// jevInfo tells /axlr-info the judge's policy, model and provider.
func TestJevInfoCarriesThePolicy(t *testing.T) {
	jev, err := compose.JevJudge(&storage.JevSettings{FinalCheck: true, Provider: "typesafe", Model: "jev-1.14.0", JudgePolicy: "axlr-v2", V2Supersede: true}, func(string) string { return "typesafe-never-print" })
	if err != nil {
		t.Fatal(err)
	}
	info := jevInfo(jev)
	if info.Policy != "axlr-v2" || !info.Supersede || info.Model != "jev-1.14.0" || info.Provider != "TypeSafe" || info.Threshold != application.DefaultJudgeThreshold {
		t.Fatalf("info %+v", info)
	}
	jev, err = compose.JevJudge(&storage.JevSettings{Tool: true}, func(string) string { return "openrouter-never-print" })
	if info := jevInfo(jev); err != nil || info.Model != "jev-1.14" || info.Provider != "OpenRouter" || !info.Tool {
		t.Fatalf("OpenRouter info %+v %v", info, err)
	}
	if jevInfo(compose.Jev{}) != (terminal.JevInfo{}) {
		t.Fatal("Jev off has info")
	}
}

// A model whose key is not set stops nothing but itself: the launch says
// which and why, every other model works, and a run that uses it fails
// naming the variable.
func TestRunKeepsGoingWithoutTheKeyOfAModelItDoesNotUse(t *testing.T) {
	far := `{"local_models":[{"id":"local/far","url":"https://models.example.test/v1","api_key_env":"FAR_KEY","context_tokens":65536}]}`
	env := cliEnv(t)
	writeSettings(t, env, far)
	var output bytes.Buffer
	called := false
	code := run(context.Background(), []string{"--root", t.TempDir(), "--model", "test/model"}, func(k string) string { return env[k] }, func(tea.Model) error { called = true; return nil }, &output)
	if code != 0 || !called || !strings.Contains(output.String(), "unavailable: local model local/far") || !strings.Contains(output.String(), "FAR_KEY") {
		t.Fatalf("code=%d called=%v output=%s", code, called, &output)
	}

	env = cliEnv(t)
	writeSettings(t, env, far)
	code, _, stderr := execRun(t, env, "--root", t.TempDir(), "--model", "local/far", "--exec", "hello", "--json")
	if code == 0 || !strings.Contains(stderr, "FAR_KEY") {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
}
