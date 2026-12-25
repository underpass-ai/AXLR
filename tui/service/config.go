package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/adapters/storage"
)

type EngineConfig struct {
	Endpoint   string `json:"endpoint"`
	ServerName string `json:"server_name"`
	TLSDir     string `json:"tls_dir"`
	Command    string `json:"command"`
}

type Config struct {
	APIListen       string `json:"api_listen"`
	GRPCListen      string `json:"grpc_listen,omitempty"`
	ProbeListen     string `json:"probe_listen"`
	Workspace       string `json:"workspace"`
	StateDir        string `json:"state_dir"`
	ServerCertFile  string `json:"server_cert_file"`
	ServerKeyFile   string `json:"server_key_file"`
	ClientCAFile    string `json:"client_ca_file"`
	PrincipalsFile  string `json:"principals_file"`
	ModelAPIKeyFile string `json:"model_api_key_file"`
	// SettingsFile is a console settings.json the service reads for what
	// the console's loop reads there: local models, the context cap, Jev,
	// forged tools and catalogs, the cost cap and the exec sandbox. Empty
	// keeps the defaults.
	SettingsFile string `json:"settings_file,omitempty"`
	// AllowedModels are the only models a session may use, its routing's
	// candidates included; empty allows every model.
	AllowedModels []string `json:"allowed_models,omitempty"`
	// TurnToolCalls, MaxSessionUSD and Sandbox are the console settings'
	// turn_tool_calls, max_session_usd and exec_sandbox, with their ranges;
	// one given here wins over the settings file, zero included.
	TurnToolCalls *int                         `json:"turn_tool_calls,omitempty"`
	MaxSessionUSD *float64                     `json:"max_session_usd,omitempty"`
	Sandbox       *storage.ExecSandboxSettings `json:"sandbox,omitempty"`
	// Approvals says what runs without an approver; empty leaves every
	// call but the loop's own reads to one.
	Approvals ApprovalConfig `json:"approvals,omitzero"`
	// AllowUnconfinedForging true lets the model forge tools although no
	// sandbox is required of the service's commands.
	AllowUnconfinedForging bool `json:"allow_unconfined_forging,omitempty"`
	// MCPServers are the MCP servers registered besides the engines.
	MCPServers []MCPServerConfig `json:"mcp_servers,omitempty"`
	KMP        EngineConfig      `json:"kmp"`
	MADE       EngineConfig      `json:"made"`
}

func LoadConfig(path string) (Config, error) {
	if !filepath.IsAbs(path) {
		return Config{}, errors.New("config path must be absolute")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	if len(data) > 64<<10 {
		return Config{}, errors.New("config exceeds 64 KiB")
	}
	var cfg Config
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&cfg); err != nil {
		return Config{}, err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return Config{}, errors.New("trailing config data")
	}
	return cfg, cfg.Validate()
}

// Settings are the console settings the service composes its turns with:
// those of the settings file, under the limits and the sandbox this
// configuration names.
func (c Config) Settings(file storage.UserSettings) (storage.UserSettings, error) {
	if c.TurnToolCalls != nil {
		file.TurnToolCalls = *c.TurnToolCalls
	}
	if c.MaxSessionUSD != nil {
		file.MaxSessionUSD = *c.MaxSessionUSD
	}
	if c.Sandbox != nil {
		file.Sandbox = c.Sandbox
	}
	return file, file.Validate()
}

// InstallOnly reports a service whose model may not forge tools: a forged
// tool is a program the model writes, so it needs a sandbox its runs cannot
// skip, or the operator's word that they run without one.
func (c Config) InstallOnly(sandbox storage.ExecSandboxSettings) bool {
	return !c.AllowUnconfinedForging && sandbox.Mode != "required"
}

// engineIDs are the plugins every service needs.
var engineIDs = []string{"kmp", "made"}

// pluginIDs are the plugins the service registers, the engines first.
func (c Config) pluginIDs() []string {
	ids := slices.Clone(engineIDs)
	for _, server := range c.MCPServers {
		ids = append(ids, server.Name)
	}
	return ids
}

// OptionalServers are the plugins the service runs without.
func (c Config) OptionalServers() []root.PluginID {
	var ids []root.PluginID
	for _, server := range c.MCPServers {
		ids = append(ids, root.PluginID(server.Name))
	}
	return ids
}

// AllowsModel reports a model allowed_models admits.
func (c Config) AllowsModel(model root.ModelID) bool {
	return len(c.AllowedModels) == 0 || slices.Contains(c.AllowedModels, string(model))
}

func (c Config) Validate() error {
	allowed := map[string]bool{}
	for _, model := range c.AllowedModels {
		if _, err := root.NewModelID(model); err != nil {
			return fmt.Errorf("allowed_models: %q is not a model ID", model)
		}
		if allowed[model] {
			return fmt.Errorf("allowed_models: %q is listed twice", model)
		}
		allowed[model] = true
	}
	if _, err := c.Settings(storage.DefaultUserSettings()); err != nil {
		return err
	}
	if err := validateMCPServers(c.MCPServers, engineIDs); err != nil {
		return err
	}
	if err := c.Approvals.validate(engineIDs); err != nil {
		return err
	}
	if c.APIListen == "" || c.ProbeListen == "" {
		return errors.New("API and probe listeners are required")
	}
	probeHost, _, err := net.SplitHostPort(c.ProbeListen)
	if err != nil || net.ParseIP(probeHost) == nil || !net.ParseIP(probeHost).IsLoopback() {
		return errors.New("probe listener must bind loopback")
	}
	if _, _, err := net.SplitHostPort(c.APIListen); err != nil {
		return errors.New("invalid API listener")
	}
	if c.GRPCListen != "" {
		if _, _, err := net.SplitHostPort(c.GRPCListen); err != nil {
			return errors.New("invalid gRPC listener")
		}
		if c.GRPCListen == c.APIListen || c.GRPCListen == c.ProbeListen {
			return errors.New("gRPC listener must be separate from API and probes")
		}
	}
	for name, value := range map[string]string{"workspace": c.Workspace, "state_dir": c.StateDir, "server_cert_file": c.ServerCertFile, "server_key_file": c.ServerKeyFile, "client_ca_file": c.ClientCAFile, "principals_file": c.PrincipalsFile, "model_api_key_file": c.ModelAPIKeyFile} {
		if !filepath.IsAbs(value) || strings.ContainsRune(value, 0) {
			return fmt.Errorf("%s must be an absolute path", name)
		}
	}
	if c.SettingsFile != "" && (!filepath.IsAbs(c.SettingsFile) || strings.ContainsRune(c.SettingsFile, 0)) {
		return errors.New("settings_file must be an absolute path")
	}
	for name, engine := range map[string]EngineConfig{"kmp": c.KMP, "made": c.MADE} {
		if engine.Endpoint == "" || engine.ServerName == "" || !filepath.IsAbs(engine.TLSDir) || !filepath.IsAbs(engine.Command) {
			return fmt.Errorf("%s requires endpoint, server name, TLS directory and command", name)
		}
		if _, _, err := net.SplitHostPort(engine.Endpoint); err != nil {
			return fmt.Errorf("%s endpoint must be host:port", name)
		}
	}
	return nil
}
