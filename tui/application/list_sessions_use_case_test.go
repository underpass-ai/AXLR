package application

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

type savedSummaries []domain.SessionSummary

func (s savedSummaries) List(context.Context) ([]domain.SessionSummary, error) {
	return append([]domain.SessionSummary(nil), s...), nil
}

type titleLabels struct {
	labels map[domain.SessionID]domain.SessionLabel
	err    error
}

func (l *titleLabels) Load(context.Context) (map[domain.SessionID]domain.SessionLabel, error) {
	return l.labels, l.err
}

func (l *titleLabels) Set(_ context.Context, id domain.SessionID, label domain.SessionLabel) error {
	l.labels[id] = label
	return l.err
}

func (l *titleLabels) Initialize(_ context.Context, id domain.SessionID, _ domain.SessionLabel) (domain.SessionLabel, error) {
	return l.labels[id], l.err
}

func TestListSessionsPagesOwnedSessionsNewestFirst(t *testing.T) {
	start := time.Unix(1000, 0)
	var saved savedSummaries
	for i := range 7 {
		owner := "alice"
		if i%3 == 2 {
			owner = "bob"
		}
		// Two of alice's sessions share an instant: the ID breaks the tie.
		at := start.Add(time.Duration(i/2) * time.Second)
		saved = append(saved, domain.SessionSummary{ID: domain.SessionID(fmt.Sprintf("%032x", i)), Owner: owner, Title: root.Text(fmt.Sprintf("prompt %d\nmore", i)), UpdatedAt: at})
	}
	named := saved[0].ID
	list := ListSessionsUseCase{Sessions: saved, Labels: &titleLabels{labels: map[domain.SessionID]domain.SessionLabel{named: {Title: "Named"}}}}
	collect := func(query ListSessionsQuery) (ids []domain.SessionID, titles []root.Text) {
		for pages := 0; ; pages++ {
			if pages > len(saved) {
				t.Fatal("the pages never end")
			}
			page, err := list.Execute(context.Background(), query)
			if err != nil {
				t.Fatal(err)
			}
			if len(page.Sessions) > query.Limit {
				t.Fatalf("a page of %d", len(page.Sessions))
			}
			for _, session := range page.Sessions {
				ids, titles = append(ids, session.ID), append(titles, session.Title)
			}
			if page.Next.IsZero() {
				return ids, titles
			}
			query.After = page.Next
		}
	}
	mine, titles := collect(ListSessionsQuery{Owner: "alice", Limit: 2})
	want := []domain.SessionID{saved[6].ID, saved[4].ID, saved[3].ID, saved[0].ID, saved[1].ID}
	if fmt.Sprint(mine) != fmt.Sprint(want) {
		t.Fatalf("alice's sessions: %v, want %v", mine, want)
	}
	if fmt.Sprint(titles) != "[prompt 6 prompt 4 prompt 3 Named prompt 1]" {
		t.Fatalf("titles: %v", titles)
	}
	if all, _ := collect(ListSessionsQuery{Everyone: true, Limit: 7}); len(all) != 7 {
		t.Fatalf("an admin sees %d sessions of 7", len(all))
	}
	if none, _ := collect(ListSessionsQuery{Owner: "", Limit: 7}); len(none) != 0 {
		t.Fatalf("an unnamed owner sees %v", none)
	}
	if _, err := list.Execute(context.Background(), ListSessionsQuery{}); err == nil {
		t.Fatal("accepted a page of 0")
	}
}

func TestSetSessionTitleIsTheirsAndKeepsTheRestOfTheLabel(t *testing.T) {
	id := domain.SessionID("0123456789abcdef0123456789abcdef")
	labels := &titleLabels{labels: map[domain.SessionID]domain.SessionLabel{id: {Title: "derived", TitleDerived: true, Archived: true}}}
	if err := (SetSessionTitleUseCase{Labels: labels}).Execute(context.Background(), id, "Mine"); err != nil {
		t.Fatal(err)
	}
	if got := labels.labels[id]; got.Title != "Mine" || got.TitleDerived || !got.Archived {
		t.Fatalf("%+v", got)
	}
	if err := (SetSessionTitleUseCase{Labels: labels}).Execute(context.Background(), id, ""); err == nil {
		t.Fatal("accepted an empty title")
	}
	labels.err = errors.New("disk")
	if err := (SetSessionTitleUseCase{Labels: labels}).Execute(context.Background(), id, "Other"); err == nil {
		t.Fatal("hid a storage failure")
	}
	if err := (SetSessionTitleUseCase{}).Execute(context.Background(), id, "Other"); err == nil {
		t.Fatal("ran without a store")
	}
}
