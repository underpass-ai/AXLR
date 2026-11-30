package contract

import (
	"bytes"
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
)

// ExactFields refuses JSON whose objects name a field not spelled exactly
// as target's json tags, at every level, or name one twice. encoding/json
// matches a field's name without case, even with DisallowUnknownFields,
// and keeps the last of two: until 30 November 2026 a file with
// "Profile":"none" after "profile":"process" ran its commands unconfined
// and "Tools":{"Deny":[]} emptied a policy's deny list (issue #264). A
// map's keys are its own, a json.RawMessage or an interface is read
// later by its own reader, and a type that decodes itself is left to it;
// their objects are still refused with a key given twice. The top level
// must be an object or, for a list target, a list: null is no object.
func ExactFields(raw []byte, target any) error {
	typ := reflect.TypeOf(target)
	if typ == nil || typ.Kind() != reflect.Pointer {
		return errors.New("invalid exact-field target")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	elem := typ.Elem()
	want := json.Delim('{')
	if elem.Kind() == reflect.Slice && elem != rawMessageType {
		want = json.Delim('[')
	}
	if first, err := firstToken(raw); err != nil || first != want {
		if want == json.Delim('[') {
			return errors.New("expected a JSON list")
		}
		return errors.New("expected a JSON object")
	}
	return exactValue(decoder, elem, "", 0)
}

// maxExactDepth bounds how deep ExactFields reads: a body of a million
// brackets is refused, not walked. Contract objects nest a few levels;
// a thousand leaves room for any tool's arguments.
const maxExactDepth = 1000

var (
	rawMessageType  = reflect.TypeOf(json.RawMessage(nil))
	unmarshalerType = reflect.TypeOf((*json.Unmarshaler)(nil)).Elem()
	textType        = reflect.TypeOf((*encoding.TextUnmarshaler)(nil)).Elem()
)

func firstToken(raw []byte) (json.Token, error) {
	return json.NewDecoder(bytes.NewReader(raw)).Token()
}

// exactValue reads one value of the decoder, held to typ.
func exactValue(decoder *json.Decoder, typ reflect.Type, at string, depth int) error {
	for typ != nil && typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	opaque := typ == nil || typ == rawMessageType || typ.Kind() == reflect.Interface || reflect.PointerTo(typ).Implements(unmarshalerType) || reflect.PointerTo(typ).Implements(textType)
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delim, isDelim := token.(json.Delim)
	if !isDelim {
		return nil
	}
	if depth >= maxExactDepth {
		return errors.New("JSON nested too deep")
	}
	switch delim {
	case '[':
		var elem reflect.Type
		if !opaque && (typ.Kind() == reflect.Slice || typ.Kind() == reflect.Array) {
			elem = typ.Elem()
		}
		for i := 0; decoder.More(); i++ {
			if err := exactValue(decoder, elem, fmt.Sprintf("%s[%d]", at, i), depth+1); err != nil {
				return err
			}
		}
	case '{':
		var fields map[string]reflect.Type
		var elem reflect.Type
		switch {
		case opaque:
		case typ.Kind() == reflect.Struct:
			fields = jsonFields(typ)
		case typ.Kind() == reflect.Map:
			elem = typ.Elem()
		}
		seen := map[string]bool{}
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return err
			}
			key, _ := keyToken.(string)
			name := key
			if at != "" {
				name = at + "." + key
			}
			if seen[key] {
				return fmt.Errorf("field %q given twice", name)
			}
			seen[key] = true
			next := elem
			if fields != nil {
				field, known := fields[key]
				if !known {
					return fmt.Errorf("unknown field %q", name)
				}
				next = field
			}
			if err := exactValue(decoder, next, name, depth+1); err != nil {
				return err
			}
		}
	}
	_, err = decoder.Token() // the closing delimiter
	return err
}

// jsonFields are a struct's fields by the names encoding/json writes,
// with an untagged embedded struct's fields promoted as it does.
func jsonFields(typ reflect.Type) map[string]reflect.Type {
	out := map[string]reflect.Type{}
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		tag := field.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if field.Anonymous && name == "" {
			inner := field.Type
			if inner.Kind() == reflect.Pointer {
				inner = inner.Elem()
			}
			if inner.Kind() == reflect.Struct {
				for key, value := range jsonFields(inner) {
					if _, shadowed := out[key]; !shadowed {
						out[key] = value
					}
				}
				continue
			}
		}
		if !field.IsExported() {
			continue
		}
		if name == "" {
			name = field.Name
		}
		out[name] = field.Type
	}
	return out
}

// errTrailing is data after the one value a file holds.
var errTrailing = errors.New("trailing data")

// decodeExact decodes the one value raw holds into target: every field
// spelled as the contract's (ExactFields), none unknown, nothing after.
func decodeExact(raw []byte, target any) error {
	if err := ExactFields(raw, target); err != nil {
		return fieldError{err}
	}
	decoder := strictDecoder(raw)
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errTrailing
	}
	return nil
}

// fieldError is ExactFields' refusal, which names the field.
type fieldError struct{ error }

// contractError is a file's refusal: what the contract's object holds
// and, when a field is misspelt, unknown or given twice, which.
func contractError(contract string, err error) error {
	var field fieldError
	if errors.As(err, &field) {
		return fmt.Errorf("%s: %v", contract, field.error)
	}
	return errors.New(contract)
}
