package terminal

import (
	"fmt"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
)

type StatusBar struct {
	Locale      Locale
	Phase       domain.ProviderPhase
	State       domain.SessionStatus
	Error       string
	Waiting     bool
	WaitSeconds int
	Indicator   string
	Executing   bool
	ToolName    string
	ToolSeconds int
	// PreparingTool and PreparingBytes name the tool call being streamed and
	// the argument bytes received so far.
	PreparingTool  string
	PreparingBytes int
	// PreparingElapsed is how long the current call has been streaming.
	PreparingElapsed time.Duration
	// ReasoningBytes is how much the model has reasoned so far.
	ReasoningBytes int
	Autonomous     bool
	// Notice is a short confirmation, such as a copy, shown until the next
	// key press or for ten seconds (footer_notice.go).
	Notice string
}

func (s StatusBar) View(w int) string {
	state := s.State
	if state == "" {
		state = domain.StatusIdle
	}
	text := Translate(s.Locale, "status.prefix") + Translate(s.Locale, "status."+string(state))
	if s.Notice != "" {
		// Under an overlay this row is the only status: a notice such as
		// "press Ctrl+C again to quit" must show there too.
		text = s.Notice + " | " + text
	}
	if s.Autonomous {
		text += " | " + Translate(s.Locale, "status.autonomous")
	}
	indicator := s.Indicator
	if indicator != "" {
		indicator += "  "
	}
	if s.Waiting {
		label := Translate(s.Locale, "status.waiting")
		switch s.Phase {
		case domain.ProviderReasoning:
			label = Translate(s.Locale, "status.reasoning")
			if s.ReasoningBytes > 0 {
				label = Translatef(s.Locale, "status.reasoningProgress", formatBytes(s.ReasoningBytes))
			}
		case domain.ProviderToolCall:
			if s.PreparingTool == string(application.HostCorrectCallName) {
				label = Translatef(s.Locale, "status.correctingArguments", formatBytes(s.PreparingBytes), formatElapsedMMSS(s.PreparingElapsed))
			} else if s.PreparingTool != "" {
				label = Translatef(s.Locale, "status.preparingToolElapsed", s.PreparingTool, formatBytes(s.PreparingBytes), formatElapsedMMSS(s.PreparingElapsed))
			} else if s.PreparingElapsed > 0 || s.PreparingBytes > 0 {
				label = Translatef(s.Locale, "status.preparingToolsElapsed", formatBytes(s.PreparingBytes), formatElapsedMMSS(s.PreparingElapsed))
			} else {
				label = Translate(s.Locale, "status.preparingTools")
			}
		}
		text += fmt.Sprintf(" | %s%s · %ds", indicator, label, s.WaitSeconds)
	}
	if s.Executing {
		name := s.ToolName
		if name == "" {
			name = Translate(s.Locale, "common.tool")
		}
		text += " | " + indicator + Translatef(s.Locale, "status.executing", name, s.ToolSeconds)
	}
	if s.Error != "" {
		text += " | " + Translate(s.Locale, "status.error") + singleLine(s.Error)
	}
	return ansi.Truncate(text, w, "…")
}
