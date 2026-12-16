package application

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// A forged tool may declare its own exec timeout: axlr_forge_tool stores it
// with the registration and axlr_run_tool passes it to the runtime, so a
// benchmark or build is not killed at the fixed 30 s default.
func TestForgedToolTimeout(t *testing.T) {
	s := turnSession(t)
	forged := &forgedMemory{}
	var ran map[string]json.RawMessage
	tools := toolFunc(func(_ context.Context, _ domain.ToolIdentity, args root.JSONValue) (domain.ToolOutcome, error) {
		ran = map[string]json.RawMessage{}
		if err := json.Unmarshal(args.Bytes(), &ran); err != nil {
			t.Fatal(err)
		}
		return domain.ToolOutcome{Content: `{"status":"completed"}`}, nil
	})
	host := HostToolUseCase{Forge: forged, Tools: tools}
	forge := hostIdentity(t, domain.HostOperationForgeTool)
	run := hostIdentity(t, domain.HostOperationRunTool)

	// The forge schema offers the optional field.
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if json.Unmarshal(ForgeTool().Definition.Parameters.Bytes(), &schema) != nil || schema.Properties["timeout_ms"] == nil {
		t.Fatalf("axlr_forge_tool does not offer timeout_ms: %s", ForgeTool().Definition.Parameters.Bytes())
	}

	withTimeout := func(timeout string) string {
		var args map[string]any
		if err := json.Unmarshal([]byte(forgeArguments), &args); err != nil {
			t.Fatal(err)
		}
		var value any
		if err := json.Unmarshal([]byte(timeout), &value); err != nil {
			t.Fatal(err)
		}
		args["timeout_ms"] = value
		encoded, _ := json.Marshal(args)
		return string(encoded)
	}

	// 1. A forge with a timeout stores it and the run passes it on.
	outcome, err := host.Execute(context.Background(), s, forge, object(t, withTimeout("120000")))
	if err != nil || outcome.IsError {
		t.Fatalf("forge with timeout: %s, %v", outcome.Content, err)
	}
	if len(forged.tools) != 1 || forged.tools[0].TimeoutMS != 120000 {
		t.Fatalf("tool not registered with its timeout: %+v", forged.tools)
	}
	if !strings.Contains(string(outcome.Content), `"timeout_ms":120000`) {
		t.Fatalf("forge result does not echo the timeout: %s", outcome.Content)
	}
	if _, err := host.Execute(context.Background(), s, run, object(t, `{"name":"word_count","arguments":{"text":"one two"},"why":"count the words"}`)); err != nil {
		t.Fatal(err)
	}
	if string(ran["timeout_ms"]) != "120000" {
		t.Fatalf("run did not pass the timeout: %s", ran["timeout_ms"])
	}

	// 2. A forge without one keeps the default: no timeout_ms reaches exec.
	forged.tools = nil
	ran = nil
	if outcome, err := host.Execute(context.Background(), s, forge, object(t, forgeArguments)); err != nil || outcome.IsError {
		t.Fatalf("forge without timeout: %s, %v", outcome.Content, err)
	}
	if forged.tools[0].TimeoutMS != 0 {
		t.Fatalf("stored a timeout that was not declared: %+v", forged.tools)
	}
	if _, err := host.Execute(context.Background(), s, run, object(t, `{"name":"word_count","arguments":{"text":"one two"},"why":"count the words"}`)); err != nil {
		t.Fatal(err)
	}
	if _, ok := ran["timeout_ms"]; ok {
		t.Fatalf("run passed a timeout that was not declared: %s", ran["timeout_ms"])
	}

	// 3. A negative or over-cap timeout is refused before the card, naming
	// the field, both at the forge and in forgedArgumentError.
	for _, timeout := range []string{"-1", "300001"} {
		outcome, err := host.Execute(context.Background(), s, forge, object(t, withTimeout(timeout)))
		if err != nil || !outcome.IsError || !strings.Contains(string(outcome.Content), "timeout_ms") {
			t.Fatalf("timeout %s was not refused with timeout_ms named: %s, %v", timeout, outcome.Content, err)
		}
		if err := forgedArgumentError(context.Background(), forged, nil, s, ForgeTool(), object(t, withTimeout(timeout))); err == nil || !strings.Contains(err.Error(), "timeout_ms") {
			t.Fatalf("timeout %s passes the before-the-card check: %v", timeout, err)
		}
	}

	// 4. A registry edited by hand into an out-of-range timeout is refused
	// before the run card too.
	forged.tools = []ForgedTool{{Name: "word_count", Description: "count", InputSchema: json.RawMessage(`{"type":"object"}`), Program: "python3", Args: []string{".axlr/tools/word_count/main.py"}, Files: map[string]string{"main.py": "digest"}, TimeoutMS: -5}}
	outcome, err = host.Execute(context.Background(), s, run, object(t, `{"name":"word_count","arguments":{"text":"one"},"why":"count"}`))
	if err != nil || !outcome.IsError || !strings.Contains(string(outcome.Content), "timeout_ms") {
		t.Fatalf("hand-edited timeout was not refused: %s, %v", outcome.Content, err)
	}
}
