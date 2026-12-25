package service

import (
	"encoding/json"
	"strings"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// Ceremony states the service adds to MADE's own.
const (
	ceremonyCancelled = "CANCELLED"
	// ceremonyUnknown is a ceremony that ended without its last event: the
	// service stopped between saving the session and journaling it.
	ceremonyUnknown = "UNKNOWN"
)

// ceremonyPlace is where a ceremony stands, as its events and GetCeremony
// say it.
type ceremonyPlace struct {
	Kind         string `json:"kind"`
	Definition   string `json:"definition"`
	Version      string `json:"version"`
	Instance     string `json:"instance_id"`
	State        string `json:"state"`
	Step         string `json:"step"`
	Attempt      int    `json:"attempt"`
	AttemptLimit int    `json:"attempt_limit,omitempty"`
}

// ceremonyReceipt is what one accepted step left: the state it led to and
// the check the service ran itself.
type ceremonyReceipt struct {
	Step    string          `json:"step"`
	Attempt int             `json:"attempt"`
	State   string          `json:"state,omitempty"`
	Check   json.RawMessage `json:"check,omitempty"`
	CallID  root.ToolCallID `json:"call_id"`
}

type ceremonyEvent struct {
	Ceremony ceremonyPlace    `json:"ceremony"`
	Receipt  *ceremonyReceipt `json:"receipt,omitempty"`
}

type ceremonyView struct {
	ceremonyPlace
	Live     bool              `json:"live"`
	Receipts []ceremonyReceipt `json:"receipts"`
}

func placeOf(run domain.CeremonyRun) ceremonyPlace {
	return ceremonyPlace{Kind: strings.TrimPrefix(run.Definition, "axlr_"), Definition: run.Definition, Version: run.Version, Instance: run.Instance, State: application.CeremonyStepState(run.Step), Step: run.Step, Attempt: run.Iteration, AttemptLimit: application.AttemptLimit(run)}
}

// journalCeremony journals what the event changed in the session's ceremony:
// begun, a step accepted, ended. The session is the source; the events are
// what a client follows, and what is left to read once it has ended.
func (b *eventBatcher) journalCeremony(event application.Event) error {
	if b.session == nil {
		return nil
	}
	run, live := b.session.Ceremony()
	previous := b.ceremony
	b.ceremony = nil
	if live {
		place := placeOf(run)
		b.ceremony = &place
	}
	if live && (previous == nil || previous.Instance != run.Instance) {
		return b.appendCeremony("ceremony.started", *b.ceremony, nil)
	}
	receipt := stepReceipt(event)
	switch {
	case live && receipt != nil:
		return b.appendCeremony("ceremony.step", *b.ceremony, receipt)
	case !live && previous != nil:
		ended := *previous
		ended.State = ceremonyCancelled
		if receipt != nil {
			ended.State = receipt.State
		}
		return b.appendCeremony("ceremony.ended", ended, receipt)
	}
	return nil
}

func (b *eventBatcher) appendCeremony(kind string, place ceremonyPlace, receipt *ceremonyReceipt) error {
	payload := map[string]any{"ceremony": place}
	if receipt != nil {
		payload["receipt"] = receipt
	}
	_, err := b.server.events.Append(b.sessionID, b.operationID, kind, correlated(payload, b.session))
	return err
}

// stepReceipt reads an accepted hand-back from its result; nil for any other
// event, a refused one included.
func stepReceipt(event application.Event) *ceremonyReceipt {
	if event.Kind != application.EventToolActivity || event.Tool.Call.Name != application.HostStepDoneName || event.Tool.Outcome == nil {
		return nil
	}
	var report struct {
		Accepted  bool            `json:"accepted"`
		Step      string          `json:"step"`
		Iteration int             `json:"iteration"`
		State     string          `json:"state"`
		Check     json.RawMessage `json:"check"`
	}
	if err := json.Unmarshal([]byte(event.Tool.Outcome.Content), &report); err != nil || !report.Accepted {
		return nil
	}
	return &ceremonyReceipt{Step: report.Step, Attempt: report.Iteration, State: report.State, Check: report.Check, CallID: event.Tool.Call.ID}
}

// readCeremony is the session's last ceremony, from its events and, while it
// runs, the session itself.
func readCeremony(events []Event, session domain.Session) (ceremonyView, bool) {
	var view ceremonyView
	for _, recorded := range events {
		if !strings.HasPrefix(recorded.Type, "ceremony.") {
			continue
		}
		var said ceremonyEvent
		if err := json.Unmarshal(recorded.Payload, &said); err != nil {
			continue
		}
		if said.Ceremony.Instance != view.Instance {
			view = ceremonyView{}
		}
		view.ceremonyPlace, view.Live = said.Ceremony, recorded.Type != "ceremony.ended"
		if said.Receipt != nil {
			view.Receipts = append(view.Receipts, *said.Receipt)
		}
	}
	if run, live := session.Ceremony(); live {
		if run.Instance != view.Instance {
			view = ceremonyView{}
		}
		view.ceremonyPlace, view.Live = placeOf(run), true
	} else if view.Live {
		view.Live, view.State = false, ceremonyUnknown
	}
	if view.Receipts == nil {
		view.Receipts = []ceremonyReceipt{}
	}
	return view, view.Instance != ""
}
