package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func writeProfileSettings(t *testing.T, env map[string]string, profile, data string) string {
	t.Helper()
	dir := filepath.Join(env["HOME"], ".config", "axlr", "profiles", profile)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestConfigDirWithoutAProfileIsTheBase(t *testing.T) {
	home := t.TempDir()
	got, err := resolveConfigDir(func(k string) string { return map[string]string{"HOME": home}[k] })
	base := filepath.Join(home, ".config", "axlr")
	if err != nil || got.settings() != filepath.Join(base, "settings.json") || got.mcp() != filepath.Join(base, "mcp.json") || got.credentials() != filepath.Join(base, "credentials.json") {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := resolveConfigDir(func(string) string { return "" }); err == nil {
		t.Fatal("no HOME and no XDG_CONFIG_HOME must be refused")
	}
}

// A profile has its own settings.json and mcp.json; credentials.json stays
// shared. A bad or missing name is refused, never an empty configuration.
func TestConfigDirOfAProfile(t *testing.T) {
	config := t.TempDir()
	env := map[string]string{"XDG_CONFIG_HOME": config, "XDG_DATA_HOME": t.TempDir(), profileVariable: "qa"}
	getenv := func(k string) string { return env[k] }
	if _, err := resolveConfigDir(getenv); err == nil || !strings.Contains(err.Error(), filepath.Join(config, "axlr", "profiles", "qa")) {
		t.Fatalf("missing profile: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(config, "axlr", "profiles", "qa"), 0700); err != nil {
		t.Fatal(err)
	}
	got, err := resolveConfigDir(getenv)
	if err != nil || got.profile != "qa" || got.settings() != filepath.Join(config, "axlr", "profiles", "qa", "settings.json") || got.mcp() != filepath.Join(config, "axlr", "profiles", "qa", "mcp.json") || got.credentials() != filepath.Join(config, "axlr", "credentials.json") {
		t.Fatalf("%+v %v", got, err)
	}
	for _, bad := range []string{"../qa", "QA", "q/a", "-qa", strings.Repeat("a", 64)} {
		env[profileVariable] = bad
		if _, err := resolveConfigDir(getenv); err == nil {
			t.Fatalf("%q was accepted", bad)
		}
	}
	paths, err := resolveSetupPaths(withProfile(getenv, "qa"), "")
	if err != nil || paths.settings != got.settings() || paths.credentials != got.credentials() || paths.mcp != got.mcp() {
		t.Fatalf("setup paths %+v %v", paths, err)
	}
}

// The launch reads the profile's settings: AXLR_PROFILE names it and
// --profile wins over it.
func TestRunReadsTheProfileSettings(t *testing.T) {
	for name, tc := range map[string]struct {
		env  string
		args []string
	}{
		"variable":           {env: "bots"},
		"flag":               {args: []string{"--profile", "bots"}},
		"flag over variable": {env: "missing", args: []string{"--profile", "bots"}},
	} {
		t.Run(name, func(t *testing.T) {
			env := cliEnv(t)
			writeSettings(t, env, `{"local_models":[{"id":"local/far","url":"https://models.example.test/v1","api_key_env":"FAR_KEY","context_tokens":65536}]}`)
			dir := writeProfileSettings(t, env, "bots", `{"model":"test/model"}`)
			if tc.env != "" {
				env[profileVariable] = tc.env
			}
			var output bytes.Buffer
			called := false
			code := run(context.Background(), append([]string{"--root", t.TempDir()}, tc.args...), func(k string) string { return env[k] }, func(tea.Model) error { called = true; return nil }, &output)
			shown := output.String()
			if code != 0 || !called || !strings.Contains(shown, "settings: "+filepath.Join(dir, "settings.json")) || !strings.Contains(shown, "profile: bots") || strings.Contains(shown, "FAR_KEY") {
				t.Fatalf("code=%d called=%v output=%s", code, called, shown)
			}
		})
	}
	env := cliEnv(t)
	env[profileVariable] = "nobody"
	var output bytes.Buffer
	if code := run(context.Background(), []string{"--root", t.TempDir()}, func(k string) string { return env[k] }, func(tea.Model) error { return nil }, &output); code == 0 || !strings.Contains(output.String(), "profile nobody does not exist") {
		t.Fatalf("code=%d output=%s", code, &output)
	}
}
