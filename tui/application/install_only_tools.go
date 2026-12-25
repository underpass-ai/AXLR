package application

import (
	"context"
	"errors"
)

// ErrForgingOff refuses a tool the model designed, where only a catalog's
// signed tools may be registered.
var ErrForgingOff = errors.New("forging tools is off in this service; install a catalog's tool with " + string(HostInstallToolName))

// InstallOnlyTools is a registry that takes a catalog's tools and no forged
// ones: a host whose commands nothing confines does not register programs
// the model writes. What was forged before stays, to run or to remove.
type InstallOnlyTools struct{ ForgedToolsPort }

// Forge registers a tool a catalog signed, which its origin names.
func (t InstallOnlyTools) Forge(ctx context.Context, workspace string, tool ForgedTool, files []ForgedFile) (ForgedTool, bool, error) {
	if tool.Origin == nil {
		return ForgedTool{}, false, ErrForgingOff
	}
	return t.ForgedToolsPort.Forge(ctx, workspace, tool, files)
}

// forgingOff reports a registry that takes no forged tool.
func forgingOff(forge ForgedToolsPort) bool {
	_, off := forge.(InstallOnlyTools)
	return off
}
