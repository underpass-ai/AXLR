package application

import (
	"context"
	"errors"

	"github.com/underpass-ai/AXLR/tui/domain"
)

// SetSessionModeUseCase changes how a session's next turns work, between
// turns, among the modes that are only a policy.
type SetSessionModeUseCase struct{ Store SessionStorePort }

func (u SetSessionModeUseCase) Execute(ctx context.Context, session *domain.Session, mode domain.WorkMode) error {
	if session == nil || u.Store == nil {
		return errors.New("set mode requires session and store")
	}
	if !mode.IsPolicy() {
		return errors.New("this mode starts a ceremony")
	}
	next := *session
	if err := next.SetMode(mode); err != nil {
		return err
	}
	if err := u.Store.Save(ctx, next); err != nil {
		return err
	}
	*session = next
	return nil
}
