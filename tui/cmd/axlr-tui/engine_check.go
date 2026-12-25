package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/underpass-ai/AXLR/plugins"
	"github.com/underpass-ai/AXLR/tui/adapters/kmpstore"
	"github.com/underpass-ai/AXLR/tui/adapters/storage"
)

// engineCheckTimeout bounds how long an engine may take to list its tools.
const engineCheckTimeout = 30 * time.Second

// pluginFailures reads the manager's failed connections for the console.
func pluginFailures(manager *plugins.Manager) func() map[string]string {
	return func() map[string]string {
		failures := map[string]string{}
		for id, reason := range manager.Failures() {
			failures[id.String()] = reason
		}
		return failures
	}
}

// checkEngines starts each stdio engine of the MCP configuration once, as a
// console would, and says why those that do not answer fail. On 25 December
// 2026 the assistant called a MADE that could not start "already connected".
// KMP opens an empty store of its own, so the check touches no memory.
func checkEngines(ctx context.Context, configPath string, getenv func(string) string) (map[string]string, error) {
	registrations, err := storage.LoadMCPConfig(configPath, getenv)
	if err != nil {
		return nil, err
	}
	pinMADEEnvironment(configPath, registrations)
	scratch, err := os.MkdirTemp("", "axlr-engine-check-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(scratch)
	failures := map[string]string{}
	for _, r := range registrations {
		if !sharedEngine(r) {
			continue
		}
		if r.Manifest.ID == "kmp" {
			r.Env = kmpstore.WithStore(r.Env, filepath.Join(scratch, "kmp"))
		}
		if err := checkEngine(ctx, r); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			failures[r.Manifest.ID.String()] = err.Error()
		}
	}
	return failures, nil
}

func checkEngine(ctx context.Context, r plugins.Registration) error {
	manager, err := plugins.NewManager([]plugins.Registration{r})
	if err != nil {
		return err
	}
	defer manager.Close()
	limited, cancel := context.WithTimeout(ctx, engineCheckTimeout)
	defer cancel()
	_, err = manager.ListServer(limited, r.Manifest.ID)
	if limited.Err() != nil && ctx.Err() == nil {
		return fmt.Errorf("no answer in %s", engineCheckTimeout)
	}
	return err
}
