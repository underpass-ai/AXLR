package plugins

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/underpass-ai/AXLR/domain"
)

// A server that ends before it answers is remembered with what it wrote,
// until it connects or is unregistered; one that answers is not in the list.
func TestManagerRemembersWhyAServerDoesNotStart(t *testing.T) {
	tools := []domain.PluginToolName{"echo"}
	missing, err := NewRegistration(Manifest{ID: "missing", Command: filepath.Join(t.TempDir(), "missing-plugin"), AllowTools: tools}, nil)
	if err != nil {
		t.Fatal(err)
	}
	m, err := NewManager([]Registration{
		pluginRegistration(t, "broken", tools, "AXLR_STDERR_NOTE=config.yaml: no such file", "AXLR_DIE_AT_START=1"),
		pluginRegistration(t, "sound", tools, "AXLR_STDERR_NOTE=ready"),
		missing,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if failures := m.Failures(); len(failures) != 0 {
		t.Fatalf("before any connection: %v", failures)
	}
	if _, err := m.ListServer(ctx, "broken"); err == nil || !strings.Contains(err.Error(), "config.yaml: no such file") {
		t.Fatalf("the reason is hidden: %v", err)
	}
	if _, err := m.ListServer(ctx, "sound"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ListServer(ctx, "missing"); err == nil {
		t.Fatal("a missing command started")
	}
	failures := m.Failures()
	if len(failures) != 2 || !strings.Contains(failures["broken"], "config.yaml: no such file") || failures["missing"] == "" {
		t.Fatalf("%v", failures)
	}
	if err := m.Unregister(ctx, "broken"); err != nil {
		t.Fatal(err)
	}
	if failures := m.Failures(); failures["broken"] != "" {
		t.Fatalf("an unregistered server still fails: %v", failures)
	}
}
