package service

import (
	"encoding/json"
	"net/http"
	"testing"
)

// Issue #264: a request's fields are spelled as the contract's. A body
// with "Policy" after "policy" took the second, and "Model" was a model.
func TestCreateSessionRefusesFieldsSpelledOtherwise(t *testing.T) {
	_, ts, client, _ := testServer(t)
	for name, body := range map[string]string{
		"Policy after policy": `{"model":"test/model","policy":{"level":"observe","tools":{}},"Policy":{"level":"act-within-policy","tools":{}}}`,
		"Model":               `{"Model":"test/model"}`,
		"model twice":         `{"model":"test/model","model":"test/other"}`,
	} {
		response := apiRequest(t, client, "POST", ts.URL+"/v1/sessions", body, "")
		var failure struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		_ = json.NewDecoder(response.Body).Decode(&failure)
		response.Body.Close()
		if response.StatusCode != http.StatusBadRequest || failure.Error.Code != "invalid_json" {
			t.Fatalf("%s: status %d error %q", name, response.StatusCode, failure.Error.Code)
		}
	}
	response := apiRequest(t, client, "POST", ts.URL+"/v1/sessions", `{"model":"test/model","policy":null}`, "")
	response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("a null policy is no policy, as before: %d", response.StatusCode)
	}
}
