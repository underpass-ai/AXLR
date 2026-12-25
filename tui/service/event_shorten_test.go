package service

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// loudTool prints 1,000,000 zero bytes, as local_exec returns them.
type loudTool struct{}

func (loudTool) Execute(context.Context, domain.ToolIdentity, root.JSONValue) (domain.ToolOutcome, error) {
	content, err := json.Marshal(map[string]any{"status": "completed", "output": map[string]any{"exit_code": 0, "stdout": strings.Repeat("\x00", 1_000_000), "stderr": "ñ"}})
	return domain.ToolOutcome{Content: root.Text(content)}, err
}

// logLines keeps what the service logs.
type logLines struct {
	mu    sync.Mutex
	lines []string
}

func (l *logLines) add(line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, line)
}

func (l *logLines) naming(text string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var found []string
	for _, line := range l.lines {
		if strings.Contains(line, text) {
			found = append(found, line)
		}
	}
	return found
}

// On 25 December 2026 a command that printed 1,000,000 zero bytes, escaped
// twice, left an event the journal refused to read: GetSession answered 500
// for good, the turn had no end and the service did not start again.
func TestALoudCommandIsJournaledShortenedAndItsTurnEnds(t *testing.T) {
	model := &callingModel{tool: "local_exec", arguments: `{"program":"head","args":["-c","1000000","/dev/zero"]}`}
	s, ts, client, _ := testServerWith(t, func(_ Config, deps *Dependencies) {
		deps.Start.Continue.Models, deps.Resolve.Continue.Models = model, model
		deps.Start.Tools, deps.Resolve.Tools = loudTool{}, loudTool{}
	})
	id := startCallingTurn(t, client, ts.URL)
	journalUntil(t, s, id, "approval.required")
	approve(t, s, ts.URL, client, id, "loud-approval-key-01", 202)
	history := journalUntil(t, s, id, "turn.completed", "operation.failed", "turn.interrupted")
	if kinds := eventKinds(history); kinds[len(kinds)-1] != "turn.completed" {
		t.Fatalf("%v", kinds)
	}
	var completed struct {
		CallID  string             `json:"call_id"`
		Outcome domain.ToolOutcome `json:"outcome"`
	}
	for _, event := range history {
		if event.Type == "tool.completed" {
			if err := json.Unmarshal(event.Payload, &completed); err != nil {
				t.Fatal(err)
			}
		}
	}
	var output struct {
		Status string `json:"status"`
		Output struct{ Stdout, Stderr string }
	}
	content := string(completed.Outcome.Content)
	if err := json.Unmarshal([]byte(content), &output); err != nil || completed.CallID != "call-1" || output.Status != "completed" || output.Output.Stderr != "ñ" || !strings.Contains(output.Output.Stdout, "bytes out of this event]") {
		t.Fatalf("%v: %d bytes, %q", err, len(content), content[max(0, len(content)-200):])
	}
	status, body := answerOf(t, apiRequest(t, client, "GET", ts.URL+"/v1/sessions/"+id, "", ""))
	if status != 200 {
		t.Fatalf("%d %v", status, body["error"])
	}
	// The model reads the session's own copy, whole.
	session, err := s.sessions.Load(context.Background(), domain.SessionID(id))
	if err != nil {
		t.Fatal(err)
	}
	whole := 0
	for _, message := range session.Messages() {
		whole = max(whole, strings.Count(string(message.Content), `\u0000`))
	}
	if whole != 1_000_000 {
		t.Fatalf("the session kept %d of the 1,000,000 bytes", whole)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := NewServer(s.Config, Dependencies{})
	if err != nil {
		t.Fatal(err)
	}
	restarted.Close()
}

func TestAnEventIsShortenedAtACharacterWhateverItsShape(t *testing.T) {
	journal, err := newEventStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	id := "0123456789abcdef0123456789abcdef"
	many := map[string]any{}
	for i := range 40000 {
		many[strings.Repeat("k", 100)+jsonNumber(uint64(i))] = strings.Repeat("v", 30)
	}
	for name, payload := range map[string]any{
		"plain text":     map[string]any{"text": strings.Repeat("ñandú ", 1<<20), "revision": uint64(1<<63 + 1)},
		"a list":         map[string]any{"items": []any{strings.Repeat("<", 2<<20), 7, nil, true}, "revision": uint64(1<<63 + 1)},
		"no long text":   map[string]any{"items": many, "revision": uint64(1<<63 + 1)},
		"broken JSON":    map[string]any{"text": "{" + strings.Repeat("\x01", 2<<20), "revision": uint64(1<<63 + 1)},
		"JSON in a JSON": map[string]any{"text": `{"a":"` + strings.Repeat("é", 3<<20) + `"}`, "revision": uint64(1<<63 + 1)},
	} {
		event, err := journal.Append(id, "op", name, payload)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		history, _, err := journal.Read(id, event.Sequence-1)
		if err != nil || len(history) != 1 || !bytes.Equal(history[0].Payload, event.Payload) {
			t.Fatalf("%s: %d events, %v", name, len(history), err)
		}
		text := string(event.Payload)
		if len(text) > maxEventBytes || !utf8.ValidString(text) || strings.Contains(text, "\ufffd") || !strings.Contains(text, "bytes out of this event]") || !strings.Contains(text, `"revision":9223372036854775809`) {
			t.Errorf("%s: %d bytes ending %q", name, len(text), text[len(text)-120:])
		}
	}
}

// writeFrame appends an event as versions before 25 December 2026 did:
// whatever its size.
func writeFrame(t *testing.T, s *Server, event Event) {
	t.Helper()
	body, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	header := binary.BigEndian.AppendUint32(nil, uint32(len(body)))
	header = binary.BigEndian.AppendUint32(header, crc32.ChecksumIEEE(body))
	f, err := os.OpenFile(s.events.path(event.SessionID), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Write(append(header, body...)); err != nil {
		t.Fatal(err)
	}
}

func TestOneSessionsJournalNeverStopsTheService(t *testing.T) {
	s, ts, client, _ := testServer(t)
	seed := func() string {
		id := newServiceSession(t, ts, client)
		session, err := s.sessions.Load(context.Background(), domainID(t, id))
		if err != nil {
			t.Fatal(err)
		}
		if err := session.BeginTurn("hi", nil); err != nil {
			t.Fatal(err)
		}
		session.SetServiceMetadata("alice", 1, "op-"+id)
		if err := s.sessions.Save(context.Background(), session); err != nil {
			t.Fatal(err)
		}
		return id
	}
	large, corrupt, healthy := seed(), seed(), seed()
	payload, _ := json.Marshal(map[string]string{"text": strings.Repeat("x", 7<<20)})
	writeFrame(t, s, Event{SessionID: large, OperationID: "op-" + large, Sequence: 1, Time: time.Now(), Type: "tool.completed", Payload: payload})
	if err := os.WriteFile(s.events.path(corrupt), []byte("\xff\xff\xff\xff not a journal"), 0600); err != nil {
		t.Fatal(err)
	}
	operation, _ := newID()
	if _, _, err := s.keys.Claim("alice", "claim-of-the-corrupt", "POST", "/v1/sessions/"+corrupt+"/turns", nil, operation); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	var log logLines
	restarted, err := NewServer(s.Config, Dependencies{Log: log.add})
	if err != nil {
		t.Fatalf("one journal stopped the service: %v", err)
	}
	defer restarted.Close()
	if said := log.naming(corrupt); len(said) != 1 || len(log.lines) != 1 {
		t.Errorf("%q", log.lines)
	}
	for _, id := range []string{large, healthy} {
		history, _, err := restarted.events.Read(id, 0)
		if err != nil || len(history) == 0 || history[len(history)-1].Type != "turn.interrupted" {
			t.Errorf("%v %v", eventKinds(history), err)
		}
	}
}

// An end that cannot be journaled is a client left waiting: the service says
// so, where it said nothing until 25 December 2026.
func TestAnEndThatCannotBeJournaledIsLogged(t *testing.T) {
	var log logLines
	model := &spoilingModel{}
	s, ts, client, _ := testServerWith(t, func(_ Config, deps *Dependencies) {
		deps.Log = log.add
		deps.Start.Continue.Models = model
	})
	id := newServiceSession(t, ts, client)
	model.spoil = func() error { return os.WriteFile(s.events.path(id), []byte("\xff\xff\xff\xff not a journal"), 0600) }
	postTurn(t, s, ts, client, id, "spoiled-turn-key-001")
	deadline := time.Now().Add(eventually)
	for s.operating(id) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if said := log.naming(id); len(said) != 1 || !strings.Contains(said[0], "operation.failed") {
		t.Fatalf("%q", log.lines)
	}
}

type spoilingModel struct{ spoil func() error }

func (m *spoilingModel) Stream(context.Context, root.CompletionRequest, func(root.Text) error) (root.CompletionResult, error) {
	return root.CompletionResult{}, errors.Join(errors.New("the provider failed"), m.spoil())
}

// approve approves the session's pending call-1.
func approve(t *testing.T, s *Server, base string, client *http.Client, id, key string, want int) map[string]any {
	t.Helper()
	session, err := s.sessions.Load(context.Background(), domainID(t, id))
	if err != nil {
		t.Fatal(err)
	}
	status, body := answerOf(t, apiRequest(t, client, "POST", base+"/v1/sessions/"+id+"/approvals/call-1", `{"decision":"approve","expected_revision":`+jsonNumber(session.Export().Revision)+`}`, key))
	if status != want {
		t.Fatalf("approve: %d %v", status, body)
	}
	return body
}
