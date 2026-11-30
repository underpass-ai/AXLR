package main

import (
	"github.com/underpass-ai/AXLR/tui/adapters/terminal"
	"github.com/underpass-ai/AXLR/tui/adapters/typesafe"
	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/compose"
)

// jevInfo is what /axlr-info says of Jev: off without a judge.
func jevInfo(jev compose.Jev) terminal.JevInfo {
	judge := jev.Judge
	if judge == nil {
		return terminal.JevInfo{}
	}
	info := terminal.JevInfo{Model: jev.Model, Provider: jev.Provider.Display, Tool: judge.Tool, FinalCheck: judge.FinalCheck, Threshold: judge.Threshold, Policy: string(judge.Decisions.Policy), Supersede: judge.Decisions.Supersede}
	if info.Threshold == 0 {
		info.Threshold = application.DefaultJudgeThreshold
	}
	return info
}

// jevEnabledLine is what the launch says on stderr when Jev is on: where
// the questions and final answers go, and with which key.
func jevEnabledLine(jev compose.Jev) string {
	destination := "TypeSafe"
	if jev.Provider.Name != typesafe.ProviderTypeSafe {
		destination += " through " + jev.Provider.Display
	}
	return "Jev enabled (" + jev.Model + ", " + jev.Provider.KeyVariable + "): questions and final answers are sent to " + destination
}
