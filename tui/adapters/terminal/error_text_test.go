package terminal

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// An error the person causes is said in the console's language, wherever it
// is wrapped; any other keeps its text.
func TestErrorTextSpeaksTheConsolesLanguage(t *testing.T) {
	spanish := Theme{Locale: Spanish}
	_, session := domain.NewSessionID("x")
	_, memory := application.RefAbout("x")
	for want, err := range map[string]error{
		"Un id de sesión":           session,
		"Una referencia de memoria": memory,
		"llamada fft":               fmt.Errorf("wrapped: %w", &application.WordedError{Label: "noCatalogTool", Args: []any{"fft"}, Text: "no catalog has a tool named fft"}),
		"local/qwen atendía":        &application.LocalModelGoneError{Model: "local/qwen"},
		"disk full":                 errors.New("disk full"),
	} {
		if got := spanish.ErrorText(err); !strings.Contains(got, want) {
			t.Errorf("%q does not say %q", got, want)
		}
	}
	if got := (Theme{Locale: English}).ErrorText(session); !strings.HasPrefix(got, "A session id is 32") {
		t.Errorf("%q", got)
	}
	for label := range map[string]bool{"nothingToExport": true, "memoryRef": true, "noCatalog": true, "noToolInCatalog": true, "noCatalogTool": true, "notACheckout": true} {
		if enMessages["error."+label] == "" || esMessages["error."+label] == "" {
			t.Errorf("error.%s has no text", label)
		}
	}
}
