package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// stateEngine is a MADE that advances the debug and delivery definitions.
type stateEngine struct{ ready error }

func (e *stateEngine) Ready(context.Context, string, string) error { return e.ready }
func (*stateEngine) Start(context.Context, string, string, string, map[string]string) error {
	return nil
}
func (*stateEngine) Claim(_ context.Context, _, step, _ string, _ time.Duration) (string, error) {
	return "fence-" + step, nil
}
func (*stateEngine) Complete(context.Context, string, string, string, map[string]any) error {
	return nil
}
func (*stateEngine) Transition(_ context.Context, _, trigger string) (string, error) {
	return map[string]string{"not_reproducible": "BLOCKED", "briefed": "BUILD", "verified": "INTEGRATE", "integrated": "COMPLETED"}[trigger], nil
}
func (*stateEngine) Inspect(context.Context, string) (application.CeremonyView, error) {
	return application.CeremonyView{}, nil
}
func (*stateEngine) Cancel(context.Context, string, string) error           { return nil }
func (*stateEngine) Report(context.Context, application.HostReport) error   { return nil }
func (*stateEngine) Handoff(context.Context, application.HostHandoff) error { return nil }
func (*stateEngine) Renew(context.Context, string, string, string, time.Duration) error {
	return nil
}
func (*stateEngine) Operation(context.Context, string, string, string) (application.ClaimOperation, error) {
	return application.ClaimOperation{ID: "op", Attempt: 1}, nil
}

// exitChecks answers each check with the next exit code, zero after them.
type exitChecks struct{ exits []int }

func (c *exitChecks) Run(_ context.Context, command domain.CheckCommand) (application.CheckResult, error) {
	exit := 0
	if command.Program != "git" && len(c.exits) > 0 {
		exit, c.exits = c.exits[0], c.exits[1:]
	}
	return application.CheckResult{Ran: true, ExitCode: exit, Output: "tail", Stdout: "tail"}, nil
}

// handingModel hands back one ceremony step per request, then answers.
type handingModel struct{ steps []string }

func (m *handingModel) Stream(context.Context, root.CompletionRequest, func(root.Text) error) (root.CompletionResult, error) {
	message := root.Message{Role: root.RoleAssistant, Content: "done"}
	if len(m.steps) > 0 {
		arguments, err := root.NewJSONObject([]byte(m.steps[0]))
		if err != nil {
			return root.CompletionResult{}, err
		}
		message = root.Message{Role: root.RoleAssistant, ToolCalls: []root.ToolCall{{ID: root.ToolCallID(fmt.Sprintf("step-%d", len(m.steps))), Name: application.HostStepDoneName, Arguments: arguments}}}
		m.steps = m.steps[1:]
	}
	return root.CompletionResult{Message: message}, nil
}

func ceremonyOf(t *testing.T, recorded Event) ceremonyEvent {
	t.Helper()
	var said ceremonyEvent
	if err := json.Unmarshal(recorded.Payload, &said); err != nil {
		t.Fatal(err)
	}
	return said
}

const briefStep = `{"criteria":"greets","scope":"main.go","check_command":{"program":"go","args":["test"]}}`

func TestADeliveryCeremonyRunsWithAnApproverAndLeavesItsReceipts(t *testing.T) {
	model := &handingModel{steps: []string{briefStep, `{"summary":"first"}`, `{"summary":"second"}`, `{"report":"hecho","summary_en":"done"}`}}
	driver := &application.CeremonyDriver{Engine: &stateEngine{}, Checks: &exitChecks{exits: []int{1, 1, 0}}}
	s, ts, client, _ := testServerWith(t, func(_ Config, deps *Dependencies) {
		deps.Start.Continue.Models, deps.Resolve.Continue.Models = model, model
		deps.Start.Continue.Ceremonies, deps.Resolve.Continue.Ceremonies = driver, driver
	})
	_, created := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/sessions", `{"model":"test/model"}`, ""))
	id := created["id"].(string)
	url := ts.URL + "/v1/sessions/" + id
	if status, body := answerOf(t, apiRequest(t, client, "GET", url+"/ceremony", "", "")); status != 404 {
		t.Fatalf("%d %v", status, body)
	}
	start := `{"kind":"delivery","brief":"greet the user","expected_revision":1}`
	status, accepted := answerOf(t, apiRequest(t, client, "POST", url+"/ceremony", start, "ceremony-key-123456"))
	if status != 202 || accepted["operation_id"] == "" {
		t.Fatalf("%d %v", status, accepted)
	}
	// The check command is the approver's to decide.
	journalUntil(t, s, id, "approval.required", "operation.failed", "turn.completed")
	status, view := answerOf(t, apiRequest(t, client, "GET", url+"/ceremony", "", ""))
	if status != 200 || view["kind"] != "delivery" || view["definition"] != "axlr_delivery" || view["step"] != "brief" || view["state"] != "BRIEF" || view["live"] != true || len(view["receipts"].([]any)) != 0 {
		t.Fatalf("%d %v", status, view)
	}
	// A replay answers the same operation; another ceremony waits its turn.
	if status, replay := answerOf(t, apiRequest(t, client, "POST", url+"/ceremony", start, "ceremony-key-123456")); status != 202 || replay["operation_id"] != accepted["operation_id"] {
		t.Fatalf("%d %v", status, replay)
	}
	_, session := answerOf(t, apiRequest(t, client, "GET", url, "", ""))
	decision := fmt.Sprintf(`{"decision":"approve","expected_revision":%v}`, session["revision"])
	if status, body := answerOf(t, apiRequest(t, client, "POST", url+"/approvals/step-4", decision, "decision-key-123456")); status != 202 {
		t.Fatalf("%d %v", status, body)
	}
	history := journalUntil(t, s, id, "turn.completed", "operation.failed")
	var kinds []string
	for _, recorded := range history {
		if strings.HasPrefix(recorded.Type, "ceremony.") {
			said := ceremonyOf(t, recorded)
			kinds = append(kinds, fmt.Sprintf("%s %s %s/%d", strings.TrimPrefix(recorded.Type, "ceremony."), said.Ceremony.State, said.Ceremony.Step, said.Ceremony.Attempt))
		}
	}
	if got := strings.Join(kinds, ", "); got != "started BRIEF brief/1, step BUILD build/1, step BUILD build/2, step INTEGRATE integrate/1, ended COMPLETED integrate/1" {
		t.Fatalf("%s\n%v", got, eventKinds(history))
	}
	_, view = answerOf(t, apiRequest(t, client, "GET", url+"/ceremony", "", ""))
	receipts, _ := json.Marshal(view["receipts"])
	if view["live"] != false || view["state"] != "COMPLETED" || len(view["receipts"].([]any)) != 4 || !strings.Contains(string(receipts), `"exit_code":1`) || !strings.Contains(string(receipts), `"call_id":"step-4"`) {
		t.Fatalf("%v", view)
	}
	if _, session = answerOf(t, apiRequest(t, client, "GET", url, "", "")); session["mode"] != "normal" {
		t.Fatalf("%v", session["mode"])
	}
}

func TestACeremonyThatCannotStartSaysWhyAndLeavesTheSession(t *testing.T) {
	engine := &stateEngine{}
	driver := &application.CeremonyDriver{Engine: engine, Checks: &exitChecks{}}
	model := &handingModel{}
	s, ts, client, _ := testServerWith(t, func(_ Config, deps *Dependencies) {
		deps.Start.Continue.Models, deps.Resolve.Continue.Models = model, model
		deps.Start.Continue.Ceremonies, deps.Resolve.Continue.Ceremonies = driver, driver
	})
	create := func(body string) string {
		t.Helper()
		status, created := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/sessions", body, ""))
		if status != 201 {
			t.Fatalf("%d %v", status, created)
		}
		return created["id"].(string)
	}
	plain := create(`{"model":"test/model"}`)
	observer := create(`{"model":"test/model","policy":{"level":"observe"}}`)
	debug := `{"kind":"debug","brief":"it fails","expected_revision":1}`
	for name, tc := range map[string]struct {
		session, body, code string
		status              int
		ready               error
	}{
		"repair is the console's": {plain, `{"kind":"repair","brief":"x","expected_revision":1}`, "invalid_kind", 422, nil},
		"no brief":                {plain, `{"kind":"debug","brief":"","expected_revision":1}`, "invalid_brief", 422, nil},
		"stale":                   {plain, `{"kind":"debug","brief":"x","expected_revision":9}`, "stale_revision", 409, nil},
		"not published":           {plain, debug, "ceremony_not_prepared", 409, application.NotPreparedError(application.MissingDefinition{Name: "axlr_debug", Version: "2.0"})},
		"another digest":          {plain, debug, "ceremony_definition_differs", 409, fmt.Errorf("published: %w", application.ErrCeremonyDefinitionDiffers)},
		"MADE is away":            {plain, debug, "engine_unavailable", 503, fmt.Errorf("connection refused")},
		"a policy without steps":  {observer, debug, "invalid_state", 409, nil},
	} {
		engine.ready = tc.ready
		status, body := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/sessions/"+tc.session+"/ceremony", tc.body, "key-1234567890-"+tc.code+tc.session[:4]+fmt.Sprint(len(tc.body))))
		if status != tc.status || errorCode(body) != tc.code {
			t.Errorf("%s: %d %v", name, status, body)
		}
	}
	engine.ready = nil
	if session, err := s.loadSession(context.Background(), plain); err != nil || session.Mode() != domain.ModeNormal || session.Export().Revision != 1 {
		t.Fatalf("%s %v", session.Mode(), err)
	}
	// While one runs, the session takes neither another nor a mode. The
	// model that never hands its step back leaves it cancelled.
	model.steps = []string{briefStep}
	if status, body := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/sessions/"+plain+"/ceremony", strings.Replace(debug, "debug", "delivery", 1), "key-1234567890-runs")); status != 202 {
		t.Fatalf("%d %v", status, body)
	}
	journalUntil(t, s, plain, "approval.required", "operation.failed", "turn.completed")
	_, session := answerOf(t, apiRequest(t, client, "GET", ts.URL+"/v1/sessions/"+plain, "", ""))
	if status, body := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/sessions/"+plain+"/approvals/step-1", fmt.Sprintf(`{"decision":"deny","expected_revision":%v}`, session["revision"]), "key-1234567890-deny")); status != 202 {
		t.Fatalf("%d %v", status, body)
	}
	deadline := time.Now().Add(eventually)
	for s.operating(plain) {
		if time.Now().After(deadline) {
			t.Fatal("the denied ceremony did not end")
		}
		time.Sleep(time.Millisecond)
	}
	status, view := answerOf(t, apiRequest(t, client, "GET", ts.URL+"/v1/sessions/"+plain+"/ceremony", "", ""))
	if status != 200 || view["state"] != "CANCELLED" || view["live"] != false || len(view["receipts"].([]any)) != 0 {
		t.Fatalf("%d %v", status, view)
	}
}

// A session with a live ceremony refuses another and a new mode, and a view
// whose last event was lost says it does not know how the ceremony ended.
func TestALiveCeremonyHoldsItsSession(t *testing.T) {
	driver := &application.CeremonyDriver{Engine: &stateEngine{}, Checks: &exitChecks{}}
	s, ts, client, _ := testServerWith(t, func(_ Config, deps *Dependencies) {
		deps.Start.Continue.Ceremonies, deps.Resolve.Continue.Ceremonies = driver, driver
	})
	_, created := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/sessions", `{"model":"test/model"}`, ""))
	id := created["id"].(string)
	session, err := s.loadSession(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	run := domain.CeremonyRun{Definition: "axlr_debug", Version: "2.0", Instance: "axlr-1", Step: "diagnose", Iteration: 1, Fence: "f"}
	if err := session.SetCeremony(run); err != nil {
		t.Fatal(err)
	}
	if err := s.sessions.Save(context.Background(), session); err != nil {
		t.Fatal(err)
	}
	stored, _ := s.loadSession(context.Background(), id)
	revision := stored.Export().Revision
	for path, body := range map[string]string{"ceremony": `{"kind":"debug","brief":"x","expected_revision":%d}`, "mode": `{"mode":"review","expected_revision":%d}`} {
		if status, answer := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/sessions/"+id+"/"+path, fmt.Sprintf(body, revision), "key-1234567890-"+path)); status != 409 || errorCode(answer) != "ceremony_running" {
			t.Errorf("%s: %d %v", path, status, answer)
		}
	}
	place := placeOf(run)
	payload, _ := json.Marshal(map[string]any{"ceremony": place})
	started := []Event{{Type: "ceremony.started", Payload: payload}}
	if view, found := readCeremony(started, stored); !found || !view.Live || view.State != "DIAGNOSE" {
		t.Fatalf("%+v", view)
	}
	stored.FinishCeremony()
	if view, found := readCeremony(started, stored); !found || view.Live || view.State != "UNKNOWN" {
		t.Fatalf("%+v", view)
	}
}
