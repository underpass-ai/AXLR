package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
)

// profileVariable names the configuration profile a launch reads; --profile
// overrides it.
const profileVariable = "AXLR_PROFILE"

var profileName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// configDir is where a launch's settings.json and mcp.json live. Without a
// profile it is $XDG_CONFIG_HOME/axlr, as always. With one it is
// $XDG_CONFIG_HOME/axlr/profiles/<name>: a configuration of its own, for a
// group of bots, a project or a second way of working, so that changing one
// never breaks another. Only credentials.json stays shared, in the base.
type configDir struct {
	base    string
	dir     string
	profile string
}

// resolveConfigDir reads the profile from AXLR_PROFILE. A profile must exist
// as a directory: a misspelt name is refused rather than starting from an
// empty configuration.
func resolveConfigDir(getenv func(string) string) (configDir, error) {
	configBase := getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(configBase) {
		home := getenv("HOME")
		if !filepath.IsAbs(home) {
			return configDir{}, errors.New("absolute HOME or XDG_CONFIG_HOME is required for settings")
		}
		configBase = filepath.Join(home, ".config")
	}
	base := filepath.Join(configBase, "axlr")
	profile := getenv(profileVariable)
	if profile == "" {
		return configDir{base: base, dir: base}, nil
	}
	if !profileName.MatchString(profile) {
		return configDir{}, fmt.Errorf("profile %q: use lower-case letters, digits, - and _", profile)
	}
	dir := filepath.Join(base, "profiles", profile)
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return configDir{}, fmt.Errorf("profile %s does not exist: create %s and put its settings.json there", profile, dir)
	}
	return configDir{base: base, dir: dir, profile: profile}, nil
}

func (c configDir) settings() string    { return filepath.Join(c.dir, "settings.json") }
func (c configDir) mcp() string         { return filepath.Join(c.dir, "mcp.json") }
func (c configDir) credentials() string { return filepath.Join(c.base, "credentials.json") }

// withProfile makes --profile win over AXLR_PROFILE for everything the launch
// resolves through getenv.
func withProfile(getenv func(string) string, profile string) func(string) string {
	if profile == "" {
		return getenv
	}
	return func(name string) string {
		if name == profileVariable {
			return profile
		}
		return getenv(name)
	}
}
