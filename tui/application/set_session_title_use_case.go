package application

import (
	"context"
	"errors"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// SetSessionTitleUseCase gives a session the person's own title. It is not
// marked derived, so neither the console's titling nor the model's
// axlr_session replaces it (SessionLabelsPort.Initialize).
type SetSessionTitleUseCase struct{ Labels SessionLabelsPort }

func (u SetSessionTitleUseCase) Execute(ctx context.Context, id domain.SessionID, title root.Text) error {
	if u.Labels == nil {
		return errors.New("set session title requires a label store")
	}
	if _, err := domain.NewSessionTitle(string(title)); err != nil {
		return err
	}
	labels, err := u.Labels.Load(ctx)
	if err != nil {
		return err
	}
	label := labels[id]
	label.Title, label.TitleDerived = title, false
	// The about is left out: Set keeps the stored one, which the model may
	// have chosen since the load.
	label.About = ""
	return u.Labels.Set(ctx, id, label)
}
