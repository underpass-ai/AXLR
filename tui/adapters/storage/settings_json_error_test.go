package storage

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A settings.json that cannot be read says where.
func TestSettingsErrorsSayWhere(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	for content, want := range map[string]string{
		"{\n \"version\": 1,\n \"theme\": \n}": "line 4",
		"{\n \"version\": 1,\n}":               "line 3",
		"{\"version\": 1}\n{}":                 "line 2",
		"{\"prompt_tokens\": \"many\"}":        "prompt_tokens",
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		store, err := NewUserSettingsStore(path, DefaultUserSettings())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.Load(context.Background()); err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), path) {
			t.Errorf("%q: %v", content, err)
		}
	}
}
