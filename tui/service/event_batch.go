package service

import (
	"strings"
	"time"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// eventBatcher bounds journal writes while preserving the order of model text
// and subsequent state/tool events. Buffered text is never sent to SSE.
type eventBatcher struct {
	server      *Server
	sessionID   string
	operationID string
	actor       string
	requestID   string
	// session is the session the use case drives, read when a state event
	// ends the turn to put its result in the event; nil records none.
	session *domain.Session
	// ceremony is where the session's ceremony stood at the last event.
	ceremony    *ceremonyPlace
	text        strings.Builder
	lastPersist time.Time
	// ended is the state the last turn stopped in, held until the operation
	// ends: a turn's answer may still get Jev's follow-up, which is another
	// turn of the same operation. Until 25 December 2026 each one journaled
	// a turn.completed, and a client that sent its next turn after the first
	// was refused.
	ended domain.SessionStatus
}

func newEventBatcher(server *Server, sessionID, operationID, actor, requestID string, session *domain.Session) *eventBatcher {
	batch := &eventBatcher{server: server, sessionID: sessionID, operationID: operationID, actor: actor, requestID: requestID, session: session, lastPersist: time.Now()}
	if session != nil {
		if run, live := session.Ceremony(); live {
			place := placeOf(run)
			batch.ceremony = &place
		}
	}
	return batch
}

func (b *eventBatcher) Emit(event application.Event) error {
	if event.Kind != application.EventTextDelta {
		if err := b.Flush(); err != nil {
			return err
		}
		switch event.Kind {
		case application.EventStreamStart:
			b.ended = ""
		case application.EventState:
			if event.State == domain.StatusComplete || event.State == domain.StatusInterrupted {
				b.ended = event.State
			}
			return b.journalCeremony(event)
		}
		if err := b.server.recordApplicationEvent(b.sessionID, b.operationID, b.actor, b.requestID, event, b.session); err != nil {
			return err
		}
		return b.journalCeremony(event)
	}
	for _, char := range string(event.Text) {
		if b.text.Len()+len(string(char)) > 4096 {
			if err := b.Flush(); err != nil {
				return err
			}
		}
		b.text.WriteRune(char)
	}
	if b.text.Len() >= 4096 || time.Since(b.lastPersist) >= 100*time.Millisecond {
		return b.Flush()
	}
	return nil
}

func (b *eventBatcher) Flush() error {
	if b.text.Len() == 0 {
		return nil
	}
	text := b.text.String()
	// The session goes along for its correlation alone: a text event
	// carries no result.
	if err := b.server.recordApplicationEvent(b.sessionID, b.operationID, b.actor, b.requestID, application.Event{Kind: application.EventTextDelta, Text: root.Text(text)}, b.session); err != nil {
		return err
	}
	b.text.Reset()
	b.lastPersist = time.Now()
	return nil
}
