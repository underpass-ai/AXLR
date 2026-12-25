package storage

import "github.com/underpass-ai/AXLR/tui/dto"

type sessionBundle struct {
	Version    int                 `json:"version"`
	ExportedAt string              `json:"exported_at"`
	Host       string              `json:"host,omitempty"`
	Title      string              `json:"title,omitempty"`
	About      string              `json:"about,omitempty"`
	Snapshot   dto.SessionSnapshot `json:"snapshot"`
	Times      []string            `json:"times,omitempty"`
	Mode       string              `json:"mode,omitempty"`
	Instance   *sessionInstance    `json:"instance,omitempty"`
	Console    *sessionConsole     `json:"console,omitempty"`
	// Policy and Execution are what the session runs under, as its files
	// hold them (since 25 December 2026, bundle version 2).
	Policy    *sessionPolicy    `json:"policy,omitempty"`
	Execution *sessionExecution `json:"execution,omitempty"`
}
