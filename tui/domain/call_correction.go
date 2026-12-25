package domain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	axlr "github.com/underpass-ai/AXLR/domain"
)

const (
	// CorrectCallToolName is the tool a model corrects a refused call with:
	// it names the call and the fields to set, and the console keeps the
	// other arguments as they were sent. On 21 December 2026 a local model
	// generated a 17,650-character local_write for 11½ minutes without its
	// mode, and had to write the whole document again (issue #325).
	CorrectCallToolName axlr.ToolName = "axlr_correct_call"

	// MaxCallCorrections is how many times in a row one call's arguments
	// may be corrected; then the model sends the whole call.
	MaxCallCorrections = 3
	// CorrectablePayloadBytes is the size from which correcting a call is
	// worth it, and from which one of its fields is payload: a correction
	// keeps payload as it was sent.
	CorrectablePayloadBytes = 512
	// maxCorrectionBytes bounds what a correction sets.
	maxCorrectionBytes = 4 << 10
)

// CallCorrection is how a call was made out of a refused one: Of is the
// refused call, and Arguments what the model sent axlr_correct_call.
type CallCorrection struct {
	Of        axlr.ToolCallID
	Arguments axlr.JSONValue
}

// CorrectionHint ends the result of a call refused for its arguments that
// may be corrected, and marks it as one: CorrectCall accepts no other.
func CorrectionHint(id axlr.ToolCallID) string {
	return fmt.Sprintf("\nThe call did not run and the console keeps its arguments. Send only what is missing or wrong: %s {\"call_id\":%q,\"set\":{\"<field>\":<value>}}. Do not send the other arguments again.", CorrectCallToolName, string(id))
}

// Correctable reports whether a call that is about to be refused for its
// arguments may be corrected: they hold a payload worth keeping, are one
// readable object, and were not corrected too often already.
func (s Session) Correctable(call axlr.ToolCall) bool {
	raw := call.Arguments.Bytes()
	if len(raw) < CorrectablePayloadBytes || call.Name == CorrectCallToolName {
		return false
	}
	if _, err := objectFields(raw); err != nil {
		return false
	}
	return s.correctionsBefore(call.ID) < MaxCallCorrections
}

// correctionsBefore counts the corrections that led to a call.
func (s Session) correctionsBefore(id axlr.ToolCallID) int {
	count := 0
	for count < MaxCallCorrections {
		correction, ok := s.state.Corrections[id]
		if !ok {
			break
		}
		count, id = count+1, correction.Of
	}
	return count
}

// Corrections are the session's corrected calls, by the id of the call the
// correction made.
func (s Session) Corrections() map[axlr.ToolCallID]CallCorrection {
	return s.Export().Corrections
}

// CorrectCall turns an axlr_correct_call into the call it corrects: the
// refused call's tool and arguments, with the fields it sets, under the
// correction's own id. The result is a new call like any other: every
// check, policy and approval applies to it. The refused call is spent: a
// second correction of it is refused, and only a call of the running turn
// that the console refused for its arguments may be corrected, never one a
// person, a mode or a policy denied.
func (s *Session) CorrectCall(call axlr.ToolCall) (axlr.ToolCall, error) {
	var sent struct {
		CallID string          `json:"call_id"`
		Set    json.RawMessage `json:"set"`
	}
	decoder := json.NewDecoder(bytes.NewReader(call.Arguments.Bytes()))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&sent); err != nil || sent.CallID == "" || len(sent.Set) == 0 {
		return axlr.ToolCall{}, errors.New(`send {"call_id":"<the refused call>","set":{"<field>":<value>}}`)
	}
	if len(sent.Set) > maxCorrectionBytes {
		return axlr.ToolCall{}, fmt.Errorf("a correction sets at most %d bytes: send the complete call", maxCorrectionBytes)
	}
	id := axlr.ToolCallID(sent.CallID)
	refused, err := s.refusedCall(id)
	if err != nil {
		return axlr.ToolCall{}, err
	}
	arguments, err := setFields(refused, sent.Set)
	if err != nil {
		return axlr.ToolCall{}, err
	}
	corrections := make(map[axlr.ToolCallID]CallCorrection, len(s.state.Corrections)+1)
	for key, value := range s.state.Corrections {
		corrections[key] = value
	}
	corrections[call.ID] = CallCorrection{Of: id, Arguments: call.Arguments.Compact()}
	s.state.Corrections = corrections
	return axlr.ToolCall{ID: call.ID, Name: refused.Name, Arguments: arguments}, nil
}

// refusedCall is the call a correction may name.
func (s Session) refusedCall(id axlr.ToolCallID) (axlr.ToolCall, error) {
	const complete = ": send the complete call"
	for by, correction := range s.state.Corrections {
		if correction.Of == id {
			return axlr.ToolCall{}, fmt.Errorf("call %s was already corrected by %s"+complete, id, by)
		}
	}
	running := map[axlr.ToolCallID]bool{}
	if start := lastTurnStart(s.state.Messages); start >= 0 {
		for _, message := range s.state.Messages[start:] {
			for _, call := range message.ToolCalls {
				running[call.ID] = true
			}
		}
	}
	for _, record := range s.state.Activity {
		if record.Call.ID != id {
			continue
		}
		switch {
		case !running[id]:
			return axlr.ToolCall{}, fmt.Errorf("call %s belongs to an earlier turn"+complete, id)
		case record.Outcome == nil || record.Decision != DecisionDeny || !record.Outcome.IsError || !strings.HasSuffix(string(record.Outcome.Content), CorrectionHint(id)):
			return axlr.ToolCall{}, fmt.Errorf("call %s was not refused for arguments that can be corrected", id)
		}
		return record.Call, nil
	}
	return axlr.ToolCall{}, fmt.Errorf("this session has no call %s"+complete, id)
}

// objectField is one member of a JSON object, its value as it was written.
type objectField struct {
	name  string
	value json.RawMessage
}

// objectFields reads an object's members in order, refusing a repeated one.
func objectFields(raw []byte) ([]objectField, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	var fields []objectField
	seen := map[string]bool{}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		name, _ := token.(string)
		if seen[name] {
			return nil, fmt.Errorf("field %q is repeated", name)
		}
		seen[name] = true
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		fields = append(fields, objectField{name: name, value: value})
	}
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, errors.New("extra data after the object")
	}
	return fields, nil
}

// setFields is the refused call's arguments with set applied: a value
// replaces or adds its field, null removes it, and every other field keeps
// the bytes it was sent with.
func setFields(refused axlr.ToolCall, set json.RawMessage) (axlr.JSONValue, error) {
	fields, err := objectFields(refused.Arguments.Bytes())
	if err != nil {
		return axlr.JSONValue{}, fmt.Errorf("the arguments of call %s cannot be corrected: %w; send the complete call", refused.ID, err)
	}
	changes, err := objectFields(set)
	if err != nil || len(changes) == 0 {
		return axlr.JSONValue{}, errors.New("set is an object with the fields to correct")
	}
	for _, change := range changes {
		at := -1
		for i, field := range fields {
			if field.name == change.name {
				at = i
			}
		}
		removed := string(change.value) == "null"
		switch {
		case at < 0 && removed:
			return axlr.JSONValue{}, fmt.Errorf("the call has no field %q to remove", change.name)
		case at < 0:
			fields = append(fields, change)
		case keepsField(refused, fields[at]):
			return axlr.JSONValue{}, fmt.Errorf("field %q stays as it was sent; to change it send the complete call", change.name)
		case removed:
			fields = append(fields[:at], fields[at+1:]...)
		default:
			fields[at] = change
		}
	}
	var object bytes.Buffer
	object.WriteByte('{')
	for i, field := range fields {
		if i > 0 {
			object.WriteByte(',')
		}
		name, err := json.Marshal(field.name)
		if err != nil {
			return axlr.JSONValue{}, err
		}
		object.Write(name)
		object.WriteByte(':')
		object.Write(field.value)
	}
	object.WriteByte('}')
	return axlr.NewJSONObject(object.Bytes())
}

// keepsField reports the fields a correction may not touch: the payload,
// a path that is a workspace path, so the write goes where the refused call
// said, and the tool a bridge names.
func keepsField(call axlr.ToolCall, field objectField) bool {
	if len(field.value) >= CorrectablePayloadBytes {
		return true
	}
	var text string
	if json.Unmarshal(field.value, &text) != nil {
		return false
	}
	switch field.name {
	case "path":
		_, err := axlr.NewRelativePath(text)
		return err == nil
	case "name":
		return strings.HasPrefix(string(call.Name), "axlr_") && text != ""
	}
	return false
}

// Fields are the names of the fields a correction set, in its order.
func (c CallCorrection) Fields() []string {
	var sent struct {
		Set json.RawMessage `json:"set"`
	}
	if json.Unmarshal(c.Arguments.Bytes(), &sent) != nil {
		return nil
	}
	fields, err := objectFields(sent.Set)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(fields))
	for _, field := range fields {
		names = append(names, field.name)
	}
	return names
}
