package application

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// correctableArguments is a refusal of a call's arguments that the model
// may answer with axlr_correct_call; hint tells it how.
type correctableArguments struct {
	error
	hint string
}

func (e correctableArguments) Unwrap() error { return e.error }

// correctable adds to a refusal of a call's arguments what the schema
// accepts for the fields at fault and, when the call holds a payload worth
// keeping and the model has the tool, how to correct it without sending
// that payload again. nil stays nil.
func correctable(s domain.Session, tool domain.AvailableTool, call root.ToolCall, arguments root.JSONValue, refusal error) error {
	if refusal == nil {
		return nil
	}
	if accepted := acceptedValues(tool.Definition, arguments); accepted != "" {
		refusal = fmt.Errorf("%w (%s)", refusal, accepted)
	}
	if call.Name == HostCallToolName || !s.Correctable(call) || !hasTool(SessionTools(s, s.ToolSnapshot()), HostCorrectCallName) {
		return refusal
	}
	return correctableArguments{error: refusal, hint: domain.CorrectionHint(call.ID)}
}

// maxAcceptedFields bounds the fields a refusal explains.
const maxAcceptedFields = 4

// acceptedValues names, for each top-level field that is required and
// missing or outside its enum, what the schema takes: `mode: one of
// "create", "replace"`. It quotes the schema, never an argument.
func acceptedValues(definition root.ToolDefinition, arguments root.JSONValue) string {
	var schema struct {
		Properties map[string]struct {
			Type any               `json:"type"`
			Enum []json.RawMessage `json:"enum"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	var sent map[string]json.RawMessage
	if json.Unmarshal(definition.Parameters.Bytes(), &schema) != nil || json.Unmarshal(arguments.Bytes(), &sent) != nil {
		return ""
	}
	var names, parts []string
	for name := range schema.Properties {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		property, value := schema.Properties[name], sent[name]
		values := make([]string, 0, len(property.Enum))
		for _, option := range property.Enum {
			values = append(values, string(option))
		}
		missing := value == nil && slices.Contains(schema.Required, name)
		outside := value != nil && len(values) > 0 && !slices.Contains(values, strings.TrimSpace(string(value)))
		switch {
		case !missing && !outside:
			continue
		case len(values) > 0:
			parts = append(parts, name+": one of "+strings.Join(values, ", "))
		default:
			if kind, ok := property.Type.(string); ok {
				parts = append(parts, name+": "+kind)
			}
		}
		if len(parts) == maxAcceptedFields {
			break
		}
	}
	return strings.Join(parts, "; ")
}

// applyCorrections turns each axlr_correct_call of an answer into the call
// it corrects, before the answer joins the session: from there on it is
// that call, with its whole arguments, for the policy, the card, the
// receipt and the runtime. One that cannot be applied stays as it is and is
// refused at the head of the queue, with the reason. offered are the
// request's tools: without axlr_correct_call among them nothing is applied.
func applyCorrections(session *domain.Session, message root.Message, offered []root.ToolDefinition) root.Message {
	if !hasTool(offered, HostCorrectCallName) {
		return message
	}
	calls := append([]root.ToolCall(nil), message.ToolCalls...)
	for i, call := range calls {
		if call.Name != HostCorrectCallName {
			continue
		}
		if corrected, err := session.CorrectCall(call); err == nil {
			calls[i] = corrected
		}
	}
	message.ToolCalls = calls
	return message
}

// correctionRefusal says why a correction was not applied. fallback is the
// reason when nothing is wrong with it by now, as when it named a call of
// its own answer.
func correctionRefusal(s domain.Session, call root.ToolCall, fallback error) error {
	if _, err := s.CorrectCall(call); err != nil {
		return fmt.Errorf("%s: %w", HostCorrectCallName, err)
	}
	return fallback
}

// asSent shows the model the calls it corrected as it sent them, a call id
// and the fields it set, not the whole arguments the console made of them:
// the refused call before each already holds those, so they are not sent
// twice, and a local server keeps its prompt cache. The refused call of a
// closed turn whose correction wrote its file is shortened like any other
// write of a closed turn (closedWriteArguments), and so is the running
// turn's once that turn was compacted.
func asSent(messages []root.Message, corrections map[root.ToolCallID]domain.CallCorrection, compacted bool) []root.Message {
	if len(corrections) == 0 {
		return messages
	}
	present, results := map[root.ToolCallID]bool{}, map[root.ToolCallID]string{}
	madeBy := map[root.ToolCallID]root.ToolCallID{}
	closedBefore := 0
	for i, message := range messages {
		if personTurnStart(messages, i) {
			closedBefore = i
		}
		for _, call := range message.ToolCalls {
			present[call.ID] = true
			if correction, ok := corrections[call.ID]; ok {
				madeBy[correction.Of] = call.ID
			}
		}
		if message.Role == root.RoleTool {
			results[message.ToolCallID] = string(message.Content)
		}
	}
	out := append([]root.Message(nil), messages...)
	for i, message := range out {
		calls := append([]root.ToolCall(nil), message.ToolCalls...)
		for c, call := range calls {
			if correction, ok := corrections[call.ID]; ok && present[correction.Of] {
				calls[c].Name, calls[c].Arguments = HostCorrectCallName, correction.Arguments
				continue
			}
			last := call.ID
			for by, ok := madeBy[last]; ok; by, ok = madeBy[last] {
				last = by
			}
			if last != call.ID && (i < closedBefore || compacted) {
				recover := closedWriteRecover
				if i >= closedBefore {
					recover = compactedWriteRecover
				}
				calls[c].Arguments = closedWriteArguments(call, results[last], recover)
			}
		}
		out[i].ToolCalls = calls
	}
	return out
}
