package terminal

import (
	"slices"
	"strings"
)

// headerNow is the header with the servers that fail now.
func (m AppModel) headerNow() Header {
	h := m.Header
	if m.deps.PluginFailures != nil {
		h.Failing = m.deps.PluginFailures()
	}
	return h
}

// failingEngines heads the result of /update with the engines that do not
// start, and why: "up to date" is about their version alone.
func (m AppModel) failingEngines() string {
	failing := m.headerNow().Failing
	var b strings.Builder
	for _, engine := range slices.Sorted(slices.Values(m.Header.Engines)) {
		if reason := failing[engine]; reason != "" {
			b.WriteString(m.Theme.Icon("attention") + " " + m.Theme.Tf("update.notStarting", strings.ToUpper(engine), singleLine(reason)) + "\n\n")
		}
	}
	return b.String()
}
