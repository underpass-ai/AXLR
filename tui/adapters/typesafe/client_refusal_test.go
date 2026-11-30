package typesafe

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/underpass-ai/AXLR/tui/application"
)

// Issue #298: a refusal of the credits (402) or the key (401, 403) is a
// lasting application.JudgeRefusal that says why; another error is not.
// A local fake server stands in for TypeSafe.
func TestTypeSafeRefusalsAreLasting(t *testing.T) {
	for status, want := range map[int]string{
		http.StatusPaymentRequired: "no API credits (HTTP 402): Your organization has no available TypeSafe API credits.",
		http.StatusUnauthorized:    "rejected the API key (HTTP 401)",
		http.StatusForbidden:       "rejected the API key (HTTP 403)",
	} {
		srv := server(t, func(w http.ResponseWriter, _ map[string]any) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"detail":{"error_type":"billing_error","message":"Your organization has no available TypeSafe API credits.\nTop up."}}`)
		})
		_, err := client(t, srv).Judge(context.Background(), application.JudgementQuestion{State: "facts", Question: "Done?"})
		var refusal *application.JudgeRefusal
		if !errors.As(err, &refusal) || refusal.Status != status || !strings.Contains(refusal.Message, want) || strings.Contains(refusal.Message, "\n") {
			t.Fatalf("%d: %v", status, err)
		}
	}
	srv := server(t, func(w http.ResponseWriter, _ map[string]any) { w.WriteHeader(http.StatusInternalServerError) })
	_, err := client(t, srv).Judge(context.Background(), application.JudgementQuestion{State: "facts", Question: "Done?"})
	var refusal *application.JudgeRefusal
	if err == nil || errors.As(err, &refusal) {
		t.Fatalf("a 500 is no lasting refusal: %v", err)
	}
}
