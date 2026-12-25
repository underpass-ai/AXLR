package domain

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	axlr "github.com/underpass-ai/AXLR/domain"
)

func correctionCall(t *testing.T, id, name, arguments string) axlr.ToolCall {
	t.Helper()
	value, err := axlr.NewJSONObject([]byte(arguments))
	if err != nil {
		t.Fatal(err)
	}
	return axlr.ToolCall{ID: axlr.ToolCallID(id), Name: axlr.ToolName(name), Arguments: value}
}

func correct(t *testing.T, id, of, set string) axlr.ToolCall {
	t.Helper()
	return correctionCall(t, id, string(CorrectCallToolName), fmt.Sprintf(`{"call_id":%q,"set":%s}`, of, set))
}

// refusedSession is a running turn whose call was refused; hint says
// whether the console offered to correct it.
func refusedSession(t *testing.T, call axlr.ToolCall, hint bool) Session {
	t.Helper()
	s, err := NewSession("0123456789abcdef0123456789abcdef", Workspace(t.TempDir()), "model")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.BeginTurn("write the page", nil); err != nil {
		t.Fatal(err)
	}
	refuse(t, &s, call, hint)
	return s
}

func refuse(t *testing.T, s *Session, call axlr.ToolCall, hint bool) {
	t.Helper()
	if err := s.CompleteAssistant(axlr.CompletionResult{Message: axlr.Message{Role: axlr.RoleAssistant, ToolCalls: []axlr.ToolCall{call}}}); err != nil {
		t.Fatal(err)
	}
	content := "invalid tool invocation rejected: mode"
	if hint {
		content += CorrectionHint(call.ID)
	}
	if err := s.RecordToolOutcome(call.ID, DecisionDeny, ToolOutcome{Content: axlr.Text(content), IsError: true}); err != nil {
		t.Fatal(err)
	}
}

// page is a document whose bytes a re-encoding would change.
var page = strings.Repeat(`<p class=\"a\">caf\u00e9 & ñ\n</p>`, 40)

func pageWrite(t *testing.T, id string) axlr.ToolCall {
	t.Helper()
	return correctionCall(t, id, "local_write", `{"why":"page","path":"a.html","content":"`+page+`"}`)
}

func TestACorrectionKeepsEveryOtherByte(t *testing.T) {
	s := refusedSession(t, pageWrite(t, "one"), true)
	if !s.Correctable(pageWrite(t, "one")) {
		t.Fatal("a large write is not correctable")
	}
	got, err := s.CorrectCall(correct(t, "two", "one", `{"mode":"create","why":null}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"path":"a.html","content":"` + page + `","mode":"create"}`; string(got.Arguments.Bytes()) != want || got.ID != "two" || got.Name != "local_write" {
		t.Fatalf("got %s %s %s", got.ID, got.Name, got.Arguments.Bytes())
	}
	made := s.Corrections()["two"]
	if made.Of != "one" || strings.Join(made.Fields(), ",") != "mode,why" {
		t.Fatalf("correction %+v", made)
	}
	if _, err := s.CorrectCall(correct(t, "three", "one", `{"mode":"create"}`)); err == nil || !strings.Contains(err.Error(), "already corrected") {
		t.Fatalf("a spent call was corrected again: %v", err)
	}
}

func TestACorrectionIsRefused(t *testing.T) {
	for name, tc := range map[string]struct{ arguments, want string }{
		"unknown call":   {`{"call_id":"other","set":{"mode":"create"}}`, "no call other"},
		"no set":         {`{"call_id":"one"}`, "send {"},
		"empty set":      {`{"call_id":"one","set":{}}`, "set is an object"},
		"set no object":  {`{"call_id":"one","set":[1]}`, "set is an object"},
		"extra field":    {`{"call_id":"one","set":{"mode":"create"},"name":"local_exec"}`, "send {"},
		"payload":        {`{"call_id":"one","set":{"content":"x"}}`, `"content" stays`},
		"path":           {`{"call_id":"one","set":{"path":"b.html"}}`, `"path" stays`},
		"repeated":       {`{"call_id":"one","set":{"mode":"create","mode":"replace"}}`, "set is an object"},
		"nothing to cut": {`{"call_id":"one","set":{"mode":null}}`, "no field"},
		"too large":      {`{"call_id":"one","set":{"mode":"` + strings.Repeat("x", maxCorrectionBytes) + `"}}`, "at most"},
	} {
		t.Run(name, func(t *testing.T) {
			s := refusedSession(t, pageWrite(t, "one"), true)
			call := axlr.ToolCall{ID: "two", Name: CorrectCallToolName}
			value, err := axlr.NewJSONValue([]byte(tc.arguments))
			if err != nil {
				t.Skip("the wire refuses it already")
			}
			call.Arguments = value
			if _, err := s.CorrectCall(call); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
			if len(s.Corrections()) != 0 {
				t.Fatal("a refused correction was kept")
			}
		})
	}
}

// Only what the console refused for its arguments is corrected: not a
// person's denial, and not a call of an earlier turn.
func TestOnlyARunningTurnsInvalidCallIsCorrected(t *testing.T) {
	denied := refusedSession(t, pageWrite(t, "one"), false)
	if _, err := denied.CorrectCall(correct(t, "two", "one", `{"mode":"create"}`)); err == nil || !strings.Contains(err.Error(), "not refused for arguments") {
		t.Fatalf("a denial was corrected: %v", err)
	}
	stale := refusedSession(t, pageWrite(t, "one"), true)
	if err := stale.CompleteAssistant(axlr.CompletionResult{Message: axlr.Message{Role: axlr.RoleAssistant, Content: "stopped"}}); err != nil {
		t.Fatal(err)
	}
	if err := stale.BeginTurn("again", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := stale.CorrectCall(correct(t, "two", "one", `{"mode":"create"}`)); err == nil || !strings.Contains(err.Error(), "earlier turn") {
		t.Fatalf("a stale call was corrected: %v", err)
	}
}

func TestCorrectionsInARowAreBounded(t *testing.T) {
	s := refusedSession(t, pageWrite(t, "c0"), true)
	for i := 1; i <= MaxCallCorrections; i++ {
		call, err := s.CorrectCall(correct(t, fmt.Sprintf("c%d", i), fmt.Sprintf("c%d", i-1), `{"mode":"wrong"}`))
		if err != nil {
			t.Fatalf("correction %d: %v", i, err)
		}
		if last := i == MaxCallCorrections; s.Correctable(call) == last {
			t.Fatalf("correction %d: correctable %v", i, !last)
		}
		refuse(t, &s, call, true)
	}
}

func TestSmallAndUnreadableCallsAreNotCorrectable(t *testing.T) {
	s := refusedSession(t, pageWrite(t, "one"), true)
	if s.Correctable(correctionCall(t, "x", "local_write", `{"path":"a"}`)) {
		t.Fatal("a small call is worth sending whole")
	}
	twice := axlr.ToolCall{ID: "x", Name: "local_write"}
	value, err := axlr.NewJSONValue([]byte(`{"content":"` + page + `","content":"b"}`))
	if err == nil {
		twice.Arguments = value
		if s.Correctable(twice) {
			t.Fatal("a repeated field has no one value to keep")
		}
	}
}

func TestTheRefusedProposalOfAPath(t *testing.T) {
	write := func(id, path, content string) axlr.ToolCall {
		text, _ := json.Marshal(content)
		return correctionCall(t, id, "local_write", fmt.Sprintf(`{"path":%q,"content":%s}`, path, text))
	}
	ask := func(s Session, call axlr.ToolCall) (string, bool) {
		t.Helper()
		if err := s.CompleteAssistant(axlr.CompletionResult{Message: axlr.Message{Role: axlr.RoleAssistant, ToolCalls: []axlr.ToolCall{call}}}); err != nil {
			t.Fatal(err)
		}
		return s.Export().RefusedProposal(call.ID)
	}
	s := refusedSession(t, write("one", "docs/a.html", "ñandú\n"), false)
	if got, ok := ask(s, write("two", "./docs/a.html", "x")); !ok || got != "ñandú\n" {
		t.Fatalf("got %q %v", got, ok)
	}
	if _, ok := ask(s, write("two", "docs/b.html", "x")); ok {
		t.Fatal("compared with another path")
	}
	if _, ok := ask(s, correctionCall(t, "two", "local_exec", `{"path":"docs/a.html"}`)); ok {
		t.Fatal("compared another tool")
	}
	if _, ok := ask(refusedSession(t, correctionCall(t, "one", "local_write", `{"path":"docs/a.html"}`), false), write("two", "docs/a.html", "x")); ok {
		t.Fatal("compared with a call without content")
	}
	if _, ok := s.Export().RefusedProposal("missing"); ok {
		t.Fatal("compared a call the session does not have")
	}
	// A write that ran in between replaced the refused one.
	written := write("ran", "docs/a.html", "on disk")
	if err := s.CompleteAssistant(axlr.CompletionResult{Message: axlr.Message{Role: axlr.RoleAssistant, ToolCalls: []axlr.ToolCall{written}}}); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordToolOutcome("ran", DecisionApprove, ToolOutcome{Content: "ok"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := ask(s, write("two", "docs/a.html", "x")); ok {
		t.Fatal("compared with a proposal older than the file")
	}
	// The next turn's writes start over.
	next := refusedSession(t, write("one", "docs/a.html", "old"), false)
	if err := next.CompleteAssistant(axlr.CompletionResult{Message: axlr.Message{Role: axlr.RoleAssistant, Content: "stopped"}}); err != nil {
		t.Fatal(err)
	}
	if err := next.BeginTurn("again", nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := ask(next, write("two", "docs/a.html", "x")); ok {
		t.Fatal("compared with an earlier turn")
	}
}
