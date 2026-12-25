package application

import (
	"context"
	"errors"
	"fmt"
)

// ShownInstall is the catalog tool someone was shown before deciding: its
// name and the digests the signed index gave it. It outlives the decision,
// so the install that follows, a restart later even, writes that tool.
type ShownInstall struct {
	Catalog        string            `json:"catalog"`
	Name           string            `json:"name"`
	Version        string            `json:"version"`
	ManifestSHA256 string            `json:"manifest_sha256"`
	Files          map[string]string `json:"files"`
}

// Shown is what a decision on this staged tool is about.
func (s StagedTool) Shown() ShownInstall {
	return ShownInstall{Catalog: s.Catalog, Name: s.Entry.Name, Version: s.Entry.Version, ManifestSHA256: s.Entry.ManifestSHA256, Files: s.Entry.Files}
}

func (s ShownInstall) staged() StagedTool {
	return StagedTool{Catalog: s.Catalog, Entry: CatalogEntry{Name: s.Name, Version: s.Version, ManifestSHA256: s.ManifestSHA256, Files: s.Files}}
}

// InstallShown stages the tool again, so its collisions and digests hold at
// the time of the write, and installs it only if it is still the one shown.
// refused tells a refusal that wrote nothing from an install that failed.
func (u CatalogUseCase) InstallShown(ctx context.Context, workspace string, shown ShownInstall, installer string) (tool ForgedTool, replaced, refused bool, err error) {
	if shown.Catalog == "" || shown.Version == "" {
		return ForgedTool{}, false, true, errors.New("the install names no catalog version")
	}
	staged, err := u.Stage(ctx, workspace, InstallRequest{Name: shown.Name, Version: shown.Version, Catalog: shown.Catalog})
	if err != nil {
		return ForgedTool{}, false, true, err
	}
	if !sameStagedTool(shown.staged(), staged) {
		return ForgedTool{}, false, true, fmt.Errorf("the catalog has other files for %s since it was shown; nothing was installed", staged.Key())
	}
	tool, replaced, err = u.Install(ctx, workspace, staged, installer)
	return tool, replaced, false, err
}

// VerifiedTools are the workspace's tools, each with Broken set when its
// files are not the registered ones.
func (u CatalogUseCase) VerifiedTools(ctx context.Context, workspace string) ([]ForgedTool, error) {
	if !u.Enabled() {
		return nil, errors.New("forged tools are not enabled")
	}
	tools, err := u.Forge.List(ctx, workspace)
	if err != nil {
		return nil, err
	}
	for i := range tools {
		if err := u.Forge.Verify(ctx, workspace, tools[i]); err != nil {
			tools[i].Broken = err.Error()
		}
	}
	return tools, ctx.Err()
}
