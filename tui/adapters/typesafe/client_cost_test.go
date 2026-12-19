package typesafe

import (
	"context"
	"io"
	"net/http"
	"testing"

	"github.com/underpass-ai/AXLR/tui/application"
)

// Issue #318: the verdict carries the dollars OpenRouter reports in
// usage.cost, for the receipt, an answer it refuses included; TypeSafe's
// own API reports none, which is no cost rather than a cost of zero.
func TestTheVerdictCarriesTheCostOpenRouterReported(t *testing.T) {
	reply := func(body string) *Client {
		srv := server(t, func(w http.ResponseWriter, _ map[string]any) { _, _ = io.WriteString(w, body) })
		return openRouterClient(t, srv, "jev-1.14")
	}
	question := application.JudgementQuestion{State: "facts", Question: "Done?"}
	verdict, err := reply(`{"model":"typesafe/jev-1.14-20261120","answers":{"q":{"type":"noul","noul":0.75}},"usage":{"input_tokens":12,"cost":0.00012}}`).Judge(context.Background(), question)
	if err != nil || verdict.Cost == nil || *verdict.Cost != 0.00012 {
		t.Fatalf("answered: %+v %v", verdict, err)
	}
	verdict, err = reply(`{"model":"typesafe/jev-1.14","answers":{"q":{"type":"noul","noul":2}},"usage":{"cost":0.0003}}`).Judge(context.Background(), question)
	if err == nil || verdict.Cost == nil || *verdict.Cost != 0.0003 || verdict.Yes != nil {
		t.Fatalf("a refused answer: %+v %v", verdict, err)
	}
	for _, body := range []string{
		`{"model":"jev-1.14","answers":{"q":{"type":"noul","noul":0.5}}}`,
		`{"model":"jev-1.14","answers":{"q":{"type":"noul","noul":0.5}},"usage":{"cost":-1}}`,
		`{"model":"jev-1.14","answers":{"q":{"type":"noul","noul":0.5}},"usage":{"cost":null}}`,
	} {
		if verdict, err := reply(body).Judge(context.Background(), question); err != nil || verdict.Cost != nil {
			t.Fatalf("%s: %+v %v", body, verdict, err)
		}
	}
	srv := server(t, func(w http.ResponseWriter, _ map[string]any) {
		_, _ = io.WriteString(w, `{"model":"jev-1.14.0","answers":{"q":{"type":"noul","noul":0.5}},"usage":{"input_tokens":12,"cost":0.0001}}`)
	})
	if verdict, err := client(t, srv).Judge(context.Background(), question); err != nil || verdict.Cost != nil {
		t.Fatalf("TypeSafe: %+v %v", verdict, err)
	}
}
