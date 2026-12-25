package application

import (
	"context"
	"errors"
	"testing"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// A session a local model served is not sent to the remote provider when
// settings.json loses the model; the person choosing a model lifts it, and
// a session that never was local goes out as ever.
func TestASessionOfARemovedLocalModelIsNotSentOut(t *testing.T) {
	asked, local := 0, true
	u := ContinueTurnUseCase{Store: &memoryStore{}, LocalModel: func(root.ModelID) bool { return local }, Models: streamFunc(func(context.Context, root.CompletionRequest, func(root.Text) error) (root.CompletionResult, error) {
		asked++
		return assistant("hola"), nil
	})}
	turn := func(s *domain.Session) error {
		if err := s.BeginTurn("hola", turnTools()); err != nil {
			t.Fatal(err)
		}
		return u.Execute(context.Background(), s, nil)
	}
	s := turnSession(t)
	if err := turn(&s); err != nil || asked != 1 || s.LocalModel() != "test/model" {
		t.Fatalf("%v asked %d local %q", err, asked, s.LocalModel())
	}
	local = false
	var gone *LocalModelGoneError
	if err := turn(&s); !errors.As(err, &gone) || asked != 1 || s.LastingFailure() == "" {
		t.Fatalf("%v asked %d", err, asked)
	}
	if err := s.ChangeModel("test/model"); err != nil {
		t.Fatal(err)
	}
	if err := turn(&s); err != nil || asked != 2 {
		t.Fatalf("chosen again: %v asked %d", err, asked)
	}
	remote := turnSession(t)
	if err := turn(&remote); err != nil || asked != 3 {
		t.Fatalf("remote: %v asked %d", err, asked)
	}
}
