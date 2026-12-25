package application

import (
	"strings"
	"testing"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

func TestAcceptedValuesNameWhatTheSchemaTakes(t *testing.T) {
	definition := root.ToolDefinition{Name: "local_write", Parameters: hostJSON(t, `{"type":"object","properties":{"path":{"type":"string"},"mode":{"type":"string","enum":["create","replace"]},"limit":{"type":"integer"}},"required":["path","mode"]}`)}
	for arguments, want := range map[string]string{
		`{"path":"a"}`:                 `mode: one of "create", "replace"`,
		`{"mode":"secret-value"}`:      `mode: one of "create", "replace"; path: string`,
		`{"path":"a","mode":"create"}`: "",
	} {
		if got := acceptedValues(definition, hostJSON(t, arguments)); got != want {
			t.Fatalf("%s: got %q, want %q", arguments, got, want)
		}
	}
}

// The model sees a corrected call as it sent it, so the document it wrote
// once is not sent twice, and once the turn closed neither is the refused
// call's.
func TestACorrectedCallIsSentAsTheModelSentIt(t *testing.T) {
	document := strings.Repeat("line of the page ", 200)
	write := func(id, rest string) root.ToolCall {
		return root.ToolCall{ID: root.ToolCallID(id), Name: "local_write", Arguments: hostJSON(t, `{"path":"a.html","content":"`+document+`"`+rest+`}`)}
	}
	sent := hostJSON(t, `{"call_id":"one","set":{"mode":"create"}}`)
	corrections := map[root.ToolCallID]domain.CallCorrection{"two": {Of: "one", Arguments: sent}}
	messages := []root.Message{
		{Role: root.RoleUser, Content: "write it"},
		{Role: root.RoleAssistant, ToolCalls: []root.ToolCall{write("one", "")}},
		{Role: root.RoleTool, ToolCallID: "one", Content: "invalid"},
		{Role: root.RoleAssistant, ToolCalls: []root.ToolCall{write("two", `,"mode":"create"`)}},
		{Role: root.RoleTool, ToolCallID: "two", Content: root.Text(`{"operation":"write","path":"a.html","bytes_written":3400,"sha256":"` + strings.Repeat("a", 64) + `"}`)},
	}
	bytes := func(messages []root.Message) int {
		n := 0
		for _, message := range messages {
			for _, call := range message.ToolCalls {
				n += strings.Count(string(call.Arguments.Bytes()), document)
			}
		}
		return n
	}
	running := asSent(messages, corrections, false)
	if call := running[3].ToolCalls[0]; call.Name != HostCorrectCallName || string(call.Arguments.Bytes()) != string(sent.Bytes()) || call.ID != "two" {
		t.Fatalf("the correction is sent as %s %s", call.Name, call.Arguments.Bytes())
	}
	if bytes(running) != 1 || bytes(messages) != 2 {
		t.Fatalf("the document is sent %d times; the transcript holds it %d times", bytes(running), bytes(messages))
	}
	if !writeSucceeded(string(messages[4].Content)) {
		t.Fatal("the fixture is no successful write")
	}
	if compacted := asSent(messages, corrections, true); bytes(compacted) != 0 {
		t.Fatal("a compacted turn still sends the document")
	}
	closed := asSent(append(append([]root.Message(nil), messages...), root.Message{Role: root.RoleAssistant, Content: "done"}, root.Message{Role: root.RoleUser, Content: "next"}), corrections, false)
	if bytes(closed) != 0 {
		t.Fatal("a closed turn still sends the document")
	}
	// Without the refused call in the request the made call goes whole.
	if alone := asSent(messages[3:], corrections, false); bytes(alone) != 1 || alone[0].ToolCalls[0].Name != "local_write" {
		t.Fatalf("%+v", alone)
	}
	if got := asSent(messages, nil, false); &got[0] != &messages[0] {
		t.Fatal("a session without corrections copies its messages")
	}
}
