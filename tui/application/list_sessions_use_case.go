package application

import (
	"context"
	"errors"
	"sort"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// SessionSummariesPort lists the saved sessions.
type SessionSummariesPort interface {
	List(context.Context) ([]domain.SessionSummary, error)
}

// ListSessionsQuery asks for one page of saved sessions.
type ListSessionsQuery struct {
	// Owner keeps the sessions of one principal; Everyone lists them all.
	Owner    string
	Everyone bool
	// After is the last session of the page before; zero starts the list.
	After domain.SessionCursor
	Limit int
}

// SessionPage is one page, newest first; Next is where the page after it
// starts, zero on the last one.
type SessionPage struct {
	Sessions []domain.SessionSummary
	Next     domain.SessionCursor
}

// ListSessionsUseCase lists saved sessions with the titles the console
// shows: the person's or the model's title, or one derived from the first
// prompt.
type ListSessionsUseCase struct {
	Sessions SessionSummariesPort
	Labels   SessionLabelsPort
}

func (u ListSessionsUseCase) Execute(ctx context.Context, query ListSessionsQuery) (SessionPage, error) {
	if u.Sessions == nil || query.Limit < 1 {
		return SessionPage{}, errors.New("list sessions requires a store and a page size")
	}
	summaries, err := u.Sessions.List(ctx)
	if err != nil {
		return SessionPage{}, err
	}
	kept := summaries[:0]
	for _, summary := range summaries {
		if !query.Everyone && summary.Owner != query.Owner {
			continue
		}
		if !query.After.IsZero() && !query.After.Before(domain.CursorOf(summary)) {
			continue
		}
		kept = append(kept, summary)
	}
	sort.Slice(kept, func(i, j int) bool { return domain.CursorOf(kept[i]).Before(domain.CursorOf(kept[j])) })
	var page SessionPage
	if len(kept) > query.Limit {
		kept = kept[:query.Limit]
		page.Next = domain.CursorOf(kept[len(kept)-1])
	}
	labels := map[domain.SessionID]domain.SessionLabel{}
	if u.Labels != nil && len(kept) != 0 {
		if labels, err = u.Labels.Load(ctx); err != nil {
			return SessionPage{}, err
		}
	}
	for i := range kept {
		kept[i].Title = ListedTitle(labels[kept[i].ID], string(kept[i].Title))
	}
	page.Sessions = kept
	return page, nil
}

// ListedTitle is the title a session is listed by: its label's, or the first
// line of its first prompt, cut as a derived title is.
func ListedTitle(label domain.SessionLabel, firstPrompt string) root.Text {
	if label.Title != "" {
		return label.Title
	}
	return root.Text(titlePart(firstPrompt))
}
