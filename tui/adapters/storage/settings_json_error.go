package storage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

// settingsJSONError says where settings.json stops being readable: the line
// of a syntax error, or the setting whose value has the wrong type. Until 25
// December 2026 it said only "invalid settings.json JSON".
func settingsJSONError(path string, data []byte, err error) error {
	var syntax *json.SyntaxError
	// Read plainly, the offset counts from the file's start: a nested
	// decoder's counts from its own value.
	if plain := json.Unmarshal(data, new(any)); errors.As(plain, &syntax) {
		return fmt.Errorf("%s is not valid JSON at line %d: %s", path, lineOf(data, syntax.Offset), syntax.Error())
	}
	var kind *json.UnmarshalTypeError
	if errors.As(err, &kind) {
		if kind.Field == "" {
			return fmt.Errorf("%s: a setting holds a %s where AXLR expects %s", path, kind.Value, kind.Type)
		}
		return fmt.Errorf("%s: %s holds a %s and AXLR expects %s", path, kind.Field, kind.Value, kind.Type)
	}
	return fmt.Errorf("%s: %w", path, err)
}

// lineOf is the line of the byte at offset, counted from one.
func lineOf(data []byte, offset int64) int {
	return 1 + bytes.Count(data[:max(0, min(offset, int64(len(data))))], []byte("\n"))
}
