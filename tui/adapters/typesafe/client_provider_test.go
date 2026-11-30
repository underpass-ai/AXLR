package typesafe

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/underpass-ai/AXLR/tui/application"
)

func openRouterClient(t *testing.T, srv *httptest.Server, model string) *Client {
	t.Helper()
	c, err := New(Config{Provider: ProviderOpenRouter, APIKey: "key-never-print", Model: model, Endpoint: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// jev.provider names one of two routes; absent is OpenRouter, anything
// else is refused.
func TestLookupProviderDefaultsToOpenRouter(t *testing.T) {
	for name, want := range map[string]Provider{"": OpenRouter, "openrouter": OpenRouter, "typesafe": TypeSafe} {
		got, err := LookupProvider(name)
		if err != nil || got != want {
			t.Fatalf("%q: %+v %v", name, got, err)
		}
	}
	for _, name := range []string{"OpenRouter", "TypeSafe", "anthropic", " openrouter"} {
		if _, err := LookupProvider(name); err == nil || !strings.Contains(err.Error(), "jev.provider must be openrouter or typesafe") {
			t.Fatalf("%q accepted: %v", name, err)
		}
	}
	if _, err := New(Config{Provider: "other", APIKey: "k"}); err == nil {
		t.Fatal("an unknown provider made a client")
	}
}

// Each provider has its endpoint, its key variable and its default model:
// OpenRouter serves jev-1.14, TypeSafe pins jev-1.14.0. Neither id is
// turned into the other.
func TestEachProviderHasItsEndpointKeyAndModel(t *testing.T) {
	if OpenRouter.Endpoint != "https://openrouter.ai/api/v1/systemone" || OpenRouter.KeyVariable != "OPENROUTER_API_KEY" || OpenRouter.DefaultModel != "jev-1.14" {
		t.Fatalf("OpenRouter %+v", OpenRouter)
	}
	if TypeSafe.Endpoint != "https://api.typesafe.ai/v1/systemone" || TypeSafe.KeyVariable != "TYPESAFE_API_KEY" || TypeSafe.DefaultModel != "jev-1.14.0" {
		t.Fatalf("TypeSafe %+v", TypeSafe)
	}
	for _, provider := range []Provider{OpenRouter, TypeSafe} {
		c, err := New(Config{Provider: provider.Name, APIKey: "k"})
		if err != nil || c.endpoint != provider.Endpoint || c.model != provider.DefaultModel {
			t.Fatalf("%s: %+v %v", provider.Name, c, err)
		}
		// The model in settings is sent as written, the other provider's
		// id included.
		other := map[string]string{ProviderOpenRouter: "jev-1.14.0", ProviderTypeSafe: "jev-1.14"}[provider.Name]
		if c, err := New(Config{Provider: provider.Name, APIKey: "k", Model: other}); err != nil || c.model != other {
			t.Fatalf("%s with %s: %+v %v", provider.Name, other, c, err)
		}
		_, err = New(Config{Provider: provider.Name})
		if !errors.Is(err, ErrMissingKey) || !strings.Contains(err.Error(), provider.KeyVariable) {
			t.Fatalf("%s without a key: %v", provider.Name, err)
		}
		for _, alias := range []string{"jev-latest", "jev-1.14-latest"} {
			if _, err := New(Config{Provider: provider.Name, APIKey: "k", Model: alias}); err == nil || !strings.Contains(err.Error(), provider.DefaultModel) {
				t.Fatalf("%s accepted %s: %v", provider.Name, alias, err)
			}
		}
	}
}

// Through OpenRouter the body is TypeSafe's, with the bare id, and the key
// goes as a bearer token.
func TestOpenRouterAsksWithTheBareModel(t *testing.T) {
	srv := server(t, func(w http.ResponseWriter, body map[string]any) {
		q := body["questions"].(map[string]any)["q"].(map[string]any)
		if body["model"] != "jev-1.14" || body["state"] != "facts" || q["type"] != "noul" {
			t.Errorf("body = %v", body)
		}
		_, _ = io.WriteString(w, `{"id":"gen-1","provider":"TypeSafe","model":"typesafe/jev-1.14-20261120","answers":{"q":{"type":"noul","noul":0.75}},"usage":{"input_tokens":12,"cost":0.0001}}`)
	})
	verdict, err := openRouterClient(t, srv, "").Judge(context.Background(), application.JudgementQuestion{State: "facts", Question: "Done?"})
	if err != nil || verdict.Yes == nil || *verdict.Yes != 0.75 || verdict.Model != "jev-1.14" {
		t.Fatalf("verdict = %+v, %v", verdict, err)
	}
	// The verdict passes the axlr-v2 validation against the pinned id.
	if err := application.ValidateJudgementVerdict(application.JudgementQuestion{State: "facts", Question: "Done?"}, verdict, "jev-1.14"); err != nil {
		t.Fatal(err)
	}
}

// The answer's model is the one asked: as asked, typesafe/ and the id, or
// typesafe/, the id and an eight-digit date. TypeSafe answers as asked.
func TestTheAnsweredModelMustBeTheOneAsked(t *testing.T) {
	reply := func(model string) func(http.ResponseWriter, map[string]any) {
		return func(w http.ResponseWriter, _ map[string]any) {
			_, _ = fmt.Fprintf(w, `{"model":%q,"answers":{"q":{"type":"noul","noul":0.5}}}`, model)
		}
	}
	question := application.JudgementQuestion{State: "s", Question: "q?"}
	for _, model := range []string{"jev-1.14", "typesafe/jev-1.14", "typesafe/jev-1.14-20260917"} {
		if _, err := openRouterClient(t, server(t, reply(model)), "jev-1.14").Judge(context.Background(), question); err != nil {
			t.Errorf("OpenRouter refused %q: %v", model, err)
		}
	}
	for _, model := range []string{
		"", "jev-1.14-20260917", "typesafe/jev-1.14-2026091", "typesafe/jev-1.14-202609170", "typesafe/jev-1.14-2026091a",
		"typesafe/jev-1.14.0", "typesafe/jev-1.14-", "typesafe/jev-1.14x", "typesafe/jev-1.14_20260917", "other/jev-1.14",
		"TYPESAFE/jev-1.14", "typesafe/jev-1.13", "jev-1.14.0", "typesafe/typesafe/jev-1.14",
	} {
		_, err := openRouterClient(t, server(t, reply(model)), "jev-1.14").Judge(context.Background(), question)
		if err == nil || !strings.Contains(err.Error(), "OpenRouter answered with model") {
			t.Errorf("OpenRouter accepted %q: %v", model, err)
		}
	}
	if _, err := openRouterClient(t, server(t, reply("typesafe/jev-1.13-20260917")), "jev-1.13").Judge(context.Background(), question); err != nil {
		t.Errorf("OpenRouter refused jev-1.13's snapshot: %v", err)
	}
	if _, err := client(t, server(t, reply("jev-1.14.0"))).Judge(context.Background(), question); err != nil {
		t.Errorf("TypeSafe refused its own id: %v", err)
	}
	for _, model := range []string{"typesafe/jev-1.14.0", "typesafe/jev-1.14.0-20260917", "jev-1.14"} {
		_, err := client(t, server(t, reply(model))).Judge(context.Background(), question)
		if err == nil || !strings.Contains(err.Error(), "TypeSafe answered with model") {
			t.Errorf("TypeSafe accepted %q: %v", model, err)
		}
	}
}

// OpenRouter's refusals name OpenRouter and are as lasting as TypeSafe's;
// a model it does not serve fails the judgement with its reason.
func TestOpenRouterFailuresNameOpenRouter(t *testing.T) {
	for status, want := range map[int]string{
		http.StatusUnauthorized:    "OpenRouter rejected the API key (HTTP 401)",
		http.StatusForbidden:       "OpenRouter rejected the API key (HTTP 403)",
		http.StatusPaymentRequired: "OpenRouter refused: no API credits (HTTP 402): Insufficient credits",
	} {
		srv := server(t, func(w http.ResponseWriter, _ map[string]any) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"error":{"code":402,"message":"Insufficient credits"}}`)
		})
		_, err := openRouterClient(t, srv, "").Judge(context.Background(), application.JudgementQuestion{State: "s", Question: "q?"})
		var refusal *application.JudgeRefusal
		if !errors.As(err, &refusal) || refusal.Status != status || !strings.Contains(refusal.Message, want) || strings.Contains(refusal.Message, "key-never-print") {
			t.Fatalf("%d: %v", status, err)
		}
	}
	// A client error that names the model asked is an id OpenRouter does
	// not serve: lasting, so the console says so once. The status is not
	// pinned, since OpenRouter's is unverified.
	for status, body := range map[int]string{
		http.StatusNotFound:   `{"error":{"code":404,"message":"No endpoints found for typesafe/jev-1.13.0."}}`,
		http.StatusBadRequest: `{"error":{"code":400,"message":"jev-1.13.0 is not a valid model ID"}}`,
	} {
		srv := server(t, func(w http.ResponseWriter, _ map[string]any) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		})
		_, err := openRouterClient(t, srv, "jev-1.13.0").Judge(context.Background(), application.JudgementQuestion{State: "s", Question: "q?"})
		var refusal *application.JudgeRefusal
		if !errors.As(err, &refusal) || refusal.Status != status || !strings.HasPrefix(refusal.Message, fmt.Sprintf("OpenRouter HTTP %d: ", status)) || !strings.Contains(refusal.Message, "jev-1.13.0") {
			t.Fatalf("unserved model, %d: %v", status, err)
		}
	}
	// Any other failure fails one judgement only: another 4xx, a 5xx
	// naming the model, and TypeSafe's own errors.
	for _, tc := range []struct {
		status int
		body   string
		client func(*testing.T, *httptest.Server) *Client
	}{
		{http.StatusBadRequest, `{"error":{"message":"state too long"}}`, func(t *testing.T, s *httptest.Server) *Client { return openRouterClient(t, s, "jev-1.13.0") }},
		{http.StatusBadGateway, `{"error":{"message":"jev-1.13.0 upstream failed"}}`, func(t *testing.T, s *httptest.Server) *Client { return openRouterClient(t, s, "jev-1.13.0") }},
		{http.StatusRequestTimeout, `{"error":{"message":"jev-1.13.0 timed out"}}`, func(t *testing.T, s *httptest.Server) *Client { return openRouterClient(t, s, "jev-1.13.0") }},
		{http.StatusNotFound, `{"detail":"jev-1.14.0 not found"}`, client},
	} {
		srv := server(t, func(w http.ResponseWriter, _ map[string]any) {
			w.WriteHeader(tc.status)
			_, _ = io.WriteString(w, tc.body)
		})
		_, err := tc.client(t, srv).Judge(context.Background(), application.JudgementQuestion{State: "s", Question: "q?"})
		var refusal *application.JudgeRefusal
		if err == nil || errors.As(err, &refusal) || !strings.Contains(err.Error(), fmt.Sprintf("HTTP %d: ", tc.status)) {
			t.Fatalf("%d %s: %v", tc.status, tc.body, err)
		}
	}
	srv := server(t, func(w http.ResponseWriter, _ map[string]any) { _, _ = io.WriteString(w, `not json`) })
	if _, err := openRouterClient(t, srv, "").Judge(context.Background(), application.JudgementQuestion{State: "s", Question: "q?"}); err == nil || err.Error() != "invalid OpenRouter response" {
		t.Fatalf("malformed: %v", err)
	}
	for body, want := range map[string]string{`{"error":"plain"}`: "plain", `{"error":{"code":1}}`: "", `{"error":7}`: "", `[]`: "", `{"detail":"first","error":{"message":"second"}}`: "first"} {
		if got := refusalDetail([]byte(body)); got != want {
			t.Errorf("%s: %q", body, got)
		}
	}
}
