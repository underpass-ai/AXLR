package service

import "github.com/underpass-ai/AXLR/tui/adapters/storage"

// SandboxState is what the service's local commands run under, as the probe
// at start found it: the mode asked for and what came of it.
type SandboxState struct {
	Mode string `json:"mode"`
	// State is off, confined, unconfined (auto, and the host cannot
	// confine) or refused (required, and the host cannot confine: every
	// local command is refused).
	State string `json:"state"`
	// Network is false when confined commands are kept off the network.
	Network bool `json:"network"`
	// Reason is why the host cannot confine, empty when it can.
	Reason string `json:"reason,omitempty"`
}

// NewSandboxState reads the configured sandbox and why it is unavailable,
// "" when it is not.
func NewSandboxState(settings storage.ExecSandboxSettings, unavailable string) SandboxState {
	state := SandboxState{Mode: settings.Mode, State: "confined", Network: settings.AllowsNetwork(), Reason: unavailable}
	switch {
	case settings.Mode == "off":
		// Nothing confines the commands, so nothing cuts their network.
		state.State, state.Network = "off", true
	case unavailable != "" && settings.Mode == "required":
		state.State = "refused"
	case unavailable != "":
		state.State, state.Network = "unconfined", true
	}
	return state
}

func (s SandboxState) orOff() SandboxState {
	if s == (SandboxState{}) {
		return SandboxState{Mode: "off", State: "off", Network: true}
	}
	return s
}
