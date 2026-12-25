package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// waitingModel answers once released, so a test can act during its turn.
type waitingModel struct{ started, release chan struct{} }

func (m waitingModel) Stream(ctx context.Context, _ root.CompletionRequest, _ func(root.Text) error) (root.CompletionResult, error) {
	m.started <- struct{}{}
	select {
	case <-m.release:
	case <-ctx.Done():
		return root.CompletionResult{}, ctx.Err()
	}
	return root.CompletionResult{Message: root.Message{Role: root.RoleAssistant, Content: "done"}}, nil
}

// answerOf reads a response's status and JSON body.
func answerOf(t *testing.T, response *http.Response) (int, map[string]any) {
	t.Helper()
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(data, &body); err != nil {
		t.Fatalf("%s: %v", data, err)
	}
	return response.StatusCode, body
}

func errorCode(body map[string]any) string {
	envelope, _ := body["error"].(map[string]any)
	code, _ := envelope["code"].(string)
	return code
}

func seedOwnedSession(t *testing.T, s *Server, owner, prompt string) string {
	t.Helper()
	id, _ := newID()
	session, err := domain.NewSession(domain.SessionID(id), domain.Workspace(s.Config.Workspace), "test/model")
	if err != nil {
		t.Fatal(err)
	}
	if prompt != "" {
		if err := session.BeginTurn(root.Text(prompt), nil); err != nil {
			t.Fatal(err)
		}
		if err := session.CompleteAssistant(root.CompletionResult{Message: root.Message{Role: root.RoleAssistant, Content: "ok"}}); err != nil {
			t.Fatal(err)
		}
	}
	session.SetServiceMetadata(owner, 0, "")
	if err := s.sessions.Save(context.Background(), session); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestListSessionsShowsOwnSessionsAndAdminsAll(t *testing.T) {
	s, ts, client, unmapped := testServer(t)
	mine := []string{}
	for i := range 3 {
		mine = append(mine, seedOwnedSession(t, s, "alice", fmt.Sprintf("prompt %d\nsecond line", i)))
	}
	theirs := seedOwnedSession(t, s, "bob", "a secret of bob's")
	list := func(query string) (ids, titles []string, next any) {
		status, body := answerOf(t, apiRequest(t, client, "GET", ts.URL+"/v1/sessions"+query, "", ""))
		if status != 200 {
			t.Fatalf("%s: %d %v", query, status, body)
		}
		for _, item := range body["sessions"].([]any) {
			session := item.(map[string]any)
			ids, titles = append(ids, session["id"].(string)), append(titles, session["title"].(string))
			if session["model"] != "test/model" || session["status"] != "complete" || session["revision"] != float64(1) {
				t.Fatalf("%+v", session)
			}
			if _, err := time.Parse(time.RFC3339Nano, session["updated_at"].(string)); err != nil {
				t.Fatal(err)
			}
		}
		return ids, titles, body["next_cursor"]
	}
	ids, titles, next := list("")
	if len(ids) != 3 || next != nil || slices.Contains(ids, theirs) || strings.Contains(strings.Join(titles, " "), "second line") {
		t.Fatalf("%v %v %v", ids, titles, next)
	}
	// Two pages hold the same sessions in the same order.
	first, _, cursor := list("?limit=2")
	if len(first) != 2 || cursor == nil {
		t.Fatalf("%v %v", first, cursor)
	}
	second, _, end := list("?limit=2&cursor=" + cursor.(string))
	if end != nil || !slices.Equal(append(first, second...), ids) {
		t.Fatalf("pages %v + %v, want %v (next %v)", first, second, ids, end)
	}
	for query, code := range map[string]string{"?limit=0": "invalid_limit", "?limit=201": "invalid_limit", "?limit=x": "invalid_limit", "?cursor=x": "invalid_cursor", "?cursor=bm90LWEtY3Vyc29y": "invalid_cursor"} {
		if status, body := answerOf(t, apiRequest(t, client, "GET", ts.URL+"/v1/sessions"+query, "", "")); status != 400 || errorCode(body) != code {
			t.Errorf("%s: %d %v", query, status, body)
		}
	}
	if status, _ := answerOf(t, apiRequest(t, unmapped, "GET", ts.URL+"/v1/sessions", "", "")); status != 403 {
		t.Fatalf("an unmapped certificate lists sessions: %d", status)
	}
	for _, p := range s.principals {
		p.Roles["admin"] = true
	}
	if ids, _, _ := list(""); len(ids) != 4 || !slices.Contains(ids, theirs) {
		t.Fatalf("an admin sees %v", ids)
	}
	for _, p := range s.principals {
		delete(p.Roles, "admin")
		delete(p.Roles, "session_client")
	}
	if status, _ := answerOf(t, apiRequest(t, client, "GET", ts.URL+"/v1/sessions", "", "")); status != 403 {
		t.Fatalf("listed without session_client: %d", status)
	}
}

func TestSetSessionTitleOutlivesAutomaticTitles(t *testing.T) {
	s, ts, client, _ := testServer(t)
	id := seedOwnedSession(t, s, "alice", "first prompt")
	url := ts.URL + "/v1/sessions/" + id
	set := func(body, key string) (int, map[string]any) {
		return answerOf(t, apiRequest(t, client, "PATCH", url, body, key))
	}
	if status, body := set(`{"title":" Mine ","expected_revision":1}`, "title-key-1234567890"); status != 200 || body["title"] != "Mine" || body["revision"] != float64(1) {
		t.Fatalf("%d %v", status, body)
	}
	// Neither the loop's derived title nor the model's replaces it.
	for _, label := range []domain.SessionLabel{{Title: "derived", TitleDerived: true}, {Title: "from the model"}} {
		if _, err := s.deps.Labels.Initialize(context.Background(), domain.SessionID(id), label); err != nil {
			t.Fatal(err)
		}
	}
	if status, body := answerOf(t, apiRequest(t, client, "GET", url, "", "")); status != 200 || body["title"] != "Mine" || body["mode"] != "normal" {
		t.Fatalf("%d %v", status, body["title"])
	}
	if status, body := set(`{"title":"Later","expected_revision":1}`, "title-key-0987654321"); status != 200 || body["title"] != "Later" {
		t.Fatalf("%d %v", status, body)
	}
	// Replaying the first request does not bring its title back.
	if status, body := set(`{"title":" Mine ","expected_revision":1}`, "title-key-1234567890"); status != 200 || body["title"] != "Later" {
		t.Fatalf("%d %v", status, body)
	}
	for _, refused := range []struct {
		body, key string
		status    int
		code      string
	}{
		{`{"title":"Other","expected_revision":1}`, "title-key-1234567890", 409, "idempotency_conflict"},
		{`{"title":"Other","expected_revision":7}`, "title-key-stale-12345", 409, "stale_revision"},
		{`{"title":"Other","expected_revision":1}`, "", 400, "invalid_idempotency_key"},
		{`{"title":"  ","expected_revision":1}`, "title-key-empty-12345", 422, "invalid_title"},
		{`{"title":"a\nb","expected_revision":1}`, "title-key-lines-12345", 422, "invalid_title"},
	} {
		if status, body := set(refused.body, refused.key); status != refused.status || errorCode(body) != refused.code {
			t.Errorf("%s: %d %v", refused.body, status, body)
		}
	}
	url = ts.URL + "/v1/sessions/" + seedOwnedSession(t, s, "bob", "")
	if status, body := set(`{"title":"Stolen","expected_revision":1}`, "title-key-stolen-1234"); status != 403 {
		t.Fatalf("%d %v", status, body)
	}
}

func TestChangeSessionModelBetweenTurns(t *testing.T) {
	s, ts, client, _ := testServer(t)
	s.Config.AllowedModels = []string{"test/model", "other/model"}
	id := seedOwnedSession(t, s, "alice", "hello")
	change := func(id, body string) (int, map[string]any) {
		return answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/sessions/"+id+"/model", body, ""))
	}
	if status, body := change(id, `{"model":"other/model","expected_revision":1}`); status != 200 || body["model"] != "other/model" || body["revision"] != float64(2) {
		t.Fatalf("%d %v", status, body)
	}
	if session, err := s.sessions.Load(context.Background(), domain.SessionID(id)); err != nil || session.Export().Model != "other/model" || session.Export().Revision != 2 {
		t.Fatalf("%+v %v", session.Export(), err)
	}
	for _, refused := range []struct {
		body, code string
		status     int
	}{
		{`{"model":"other/model","expected_revision":1}`, "stale_revision", 409},
		{`{"model":"elsewhere/model","expected_revision":2}`, "invalid_model", 422},
		{`{"model":"","expected_revision":2}`, "invalid_model", 422},
	} {
		if status, body := change(id, refused.body); status != refused.status || errorCode(body) != refused.code {
			t.Errorf("%s: %d %v", refused.body, status, body)
		}
	}
	if status, body := change(seedOwnedSession(t, s, "bob", ""), `{"model":"other/model","expected_revision":1}`); status != 403 {
		t.Fatalf("%d %v", status, body)
	}
	if status, body := change(strings.Repeat("0", 32), `{"model":"other/model","expected_revision":1}`); status != 404 {
		t.Fatalf("%d %v", status, body)
	}
	// A call waiting for a decision belongs to the model that made it.
	waiting := seedParitySession(t, s, true)
	if status, body := change(waiting, `{"model":"other/model","expected_revision":1}`); status != 409 || errorCode(body) != "invalid_state" {
		t.Fatalf("%d %v", status, body)
	}
	// allowed_models holds for new sessions, their routing and turns too.
	for _, body := range []string{`{"model":"elsewhere/model"}`, `{"routing":{"candidates":["test/model","elsewhere/model"],"objective":"cost"}}`} {
		if status, answer := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/sessions", body, "")); status != 422 || errorCode(answer) != "invalid_model" {
			t.Errorf("%s: %d %v", body, status, answer)
		}
	}
	status, routed := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/sessions", `{"routing":{"candidates":["test/model","other/model"],"objective":"cost"}}`, ""))
	if status != 201 {
		t.Fatalf("%d %v", status, routed)
	}
	if status, body := change(routed["id"].(string), `{"model":"other/model","expected_revision":1}`); status != 409 || errorCode(body) != "invalid_state" {
		t.Fatalf("%d %v", status, body)
	}
	s.Config.AllowedModels = []string{"test/model"}
	if status, body := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/sessions/"+id+"/turns", `{"prompt":"again","expected_revision":2}`, "turn-key-1234567890")); status != 422 || errorCode(body) != "invalid_model" {
		t.Fatalf("a turn ran on a model no longer allowed: %d %v", status, body)
	}
}

// A running turn holds the session to its end: model, mode and close are
// refused at once instead of waiting for it. CloseSession waited until 25
// December 2026, and then answered stale_revision.
func TestSessionControlsAreRefusedAtOnceDuringATurn(t *testing.T) {
	model := waitingModel{started: make(chan struct{}, 1), release: make(chan struct{})}
	s, ts, client, _ := testServerWith(t, func(_ Config, deps *Dependencies) { deps.Start.Continue.Models = model })
	id := startCallingTurn(t, client, ts.URL)
	select {
	case <-model.started:
	case <-time.After(eventually):
		t.Fatal("the turn did not start")
	}
	client.Timeout = eventually
	for path, body := range map[string]string{"model": `{"model":"other/model","expected_revision":1}`, "mode": `{"mode":"review","expected_revision":1}`, "close": `{"expected_revision":1}`} {
		if status, answer := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/sessions/"+id+"/"+path, body, "")); status != 409 || errorCode(answer) != "operation_in_progress" {
			t.Errorf("%s: %d %v", path, status, answer)
		}
	}
	// A title is a label beside the transcript: it does not wait either.
	session, err := s.sessions.Load(context.Background(), domain.SessionID(id))
	if err != nil {
		t.Fatal(err)
	}
	if status, answer := answerOf(t, apiRequest(t, client, "PATCH", ts.URL+"/v1/sessions/"+id, fmt.Sprintf(`{"title":"Running","expected_revision":%d}`, session.Export().Revision), "title-key-1234567890")); status != 200 {
		t.Errorf("title: %d %v", status, answer)
	}
	close(model.release)
	journalUntil(t, s, id, "turn.completed")
}

func TestSetSessionModeTakesOnlyPolicyModes(t *testing.T) {
	s, ts, client, _ := testServer(t)
	id := seedOwnedSession(t, s, "alice", "hello")
	revision := 1
	for _, mode := range []string{"review", "writer", "research", "normal"} {
		status, body := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/sessions/"+id+"/mode", fmt.Sprintf(`{"mode":%q,"expected_revision":%d}`, mode, revision), ""))
		revision++
		if status != 200 || body["mode"] != mode || body["revision"] != float64(revision) {
			t.Fatalf("%s: %d %v", mode, status, body)
		}
		if _, body := answerOf(t, apiRequest(t, client, "GET", ts.URL+"/v1/sessions/"+id, "", "")); body["mode"] != mode {
			t.Fatalf("GetSession shows %v, want %s", body["mode"], mode)
		}
	}
	for _, mode := range []string{"", "debug", "delivery", "repair", "plan", "task", "ceremony", "Review"} {
		if status, body := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/sessions/"+id+"/mode", fmt.Sprintf(`{"mode":%q,"expected_revision":%d}`, mode, revision), "")); status != 422 || errorCode(body) != "invalid_mode" {
			t.Errorf("%q: %d %v", mode, status, body)
		}
	}
	if status, body := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/sessions", `{"model":"test/model","mode":"debug"}`, "")); status != 422 || errorCode(body) != "invalid_mode" {
		t.Errorf("%d %v", status, body)
	}
	if status, body := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/sessions/"+seedParitySession(t, s, true)+"/mode", `{"mode":"review","expected_revision":1}`, "")); status != 409 || errorCode(body) != "invalid_state" {
		t.Errorf("%d %v", status, body)
	}
}

// promptedModel makes the call its turn's prompt names, "tool arguments",
// and answers once it has the outcome: one model serves many sessions.
type promptedModel struct{}

func (promptedModel) Stream(_ context.Context, request root.CompletionRequest, _ func(root.Text) error) (root.CompletionResult, error) {
	if request.Messages[len(request.Messages)-1].Role == root.RoleTool {
		return root.CompletionResult{Message: root.Message{Role: root.RoleAssistant, Content: "done"}}, nil
	}
	for _, message := range request.Messages {
		if tool, raw, ok := strings.Cut(string(message.Content), " "); message.Role == root.RoleUser && ok {
			arguments, err := root.NewJSONObject([]byte(raw))
			if err != nil {
				return root.CompletionResult{}, err
			}
			return root.CompletionResult{Message: root.Message{Role: root.RoleAssistant, ToolCalls: []root.ToolCall{{ID: "call-1", Name: root.ToolName(tool), Arguments: arguments}}}}, nil
		}
	}
	return root.CompletionResult{}, errors.New("no prompt")
}

// The service refuses and asks as the mode's own policy, the one the
// console's loop applies, says: what Judge denies never reaches an approver,
// and nothing else that writes or runs goes without one.
func TestServiceModesFollowTheConsolesToolPolicy(t *testing.T) {
	calls := []struct{ tool, arguments string }{
		{"write", `{"path":"main.go","content":"x","mode":"create"}`},
		{"write", `{"path":"notes.md","content":"x","mode":"create"}`},
		{"exec", `{"program":"echo","args":["hello"]}`},
		{"exec", `{"program":"sh","args":[],"stdin":"echo hello"}`},
		{"read", `{"path":"sample.txt"}`},
	}
	s, ts, client, _ := testServerWith(t, func(_ Config, deps *Dependencies) {
		deps.Start.Continue.Models = promptedModel{}
		deps.Resolve.Continue.Models = promptedModel{}
	})
	type started struct {
		name, id, want string
	}
	var turns []started
	for _, mode := range []domain.WorkMode{domain.ModeNormal, domain.ModeReview, domain.ModeWriter, domain.ModeResearch} {
		for _, call := range calls {
			name := string(mode) + "/" + call.tool + " " + call.arguments
			status, created := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/sessions", fmt.Sprintf(`{"model":"test/model","mode":%q}`, mode), ""))
			if status != 201 {
				t.Fatalf("%s: %d %v", name, status, created)
			}
			id := created["id"].(string)
			prompt, _ := json.Marshal("local_" + call.tool + " " + call.arguments)
			if status, body := answerOf(t, apiRequest(t, client, "POST", ts.URL+"/v1/sessions/"+id+"/turns", fmt.Sprintf(`{"prompt":%s,"expected_revision":1}`, prompt), "turn-"+id)); status != 202 {
				t.Fatalf("%s: %d %v", name, status, body)
			}
			identity, err := domain.NewLocalToolIdentity(call.tool)
			if err != nil {
				t.Fatal(err)
			}
			arguments, err := root.NewJSONObject([]byte(call.arguments))
			if err != nil {
				t.Fatal(err)
			}
			want := "approval.required"
			if verdict, _ := mode.Judge(identity, arguments); verdict == domain.VerdictDeny || call.tool == "read" {
				want = "turn.completed"
			}
			turns = append(turns, started{name, id, want})
		}
	}
	for _, turn := range turns {
		history := journalUntil(t, s, turn.id, "approval.required", "turn.completed", "turn.interrupted", "operation.failed")
		if last := history[len(history)-1].Type; last != turn.want {
			t.Errorf("%s: %v, want it to end in %s", turn.name, eventKinds(history), turn.want)
		}
	}
}
