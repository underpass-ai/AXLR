package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"unicode/utf8"
)

const (
	// maxEventBytes is the largest event the journal writes. A larger one is
	// written with its longest texts shortened.
	maxEventBytes = 4 << 20
	// maxReadEventBytes is the largest event the journal reads. Until 25
	// December 2026 events were written whatever their size and refused past
	// 4 MiB when read: a command that printed 1,000,000 zero bytes, escaped
	// twice, left a 7 MB event that no later read got past.
	maxReadEventBytes = 64 << 20
	// minShortenedText is where shortening the texts stops: an event still
	// too large then holds too many of them, and keeps its short fields only.
	minShortenedText = 256
)

// encodeEvent encodes an event as the journal writes it. One past
// maxEventBytes keeps every field, its longest texts cut at a character with
// a mark that says how much is missing; the session the model reads keeps
// them whole.
func encodeEvent(event Event) (Event, []byte, error) {
	body, err := json.Marshal(event)
	if err != nil || len(body) <= maxEventBytes {
		return event, body, err
	}
	whole := len(event.Payload)
	payload, err := decodeJSON(event.Payload)
	if err != nil {
		return Event{}, nil, err
	}
	for limit := maxEventBytes / 4; limit >= minShortenedText; limit /= 2 {
		if event.Payload, err = json.Marshal(shorten(payload, limit)); err != nil {
			return Event{}, nil, err
		}
		if body, err = json.Marshal(event); err != nil || len(body) <= maxEventBytes {
			return event, body, err
		}
	}
	kept := map[string]any{"shortened": cutMark(whole)}
	if fields, ok := payload.(map[string]any); ok {
		for name, value := range fields {
			if data, err := json.Marshal(value); err == nil && len(data) <= minShortenedText && len(kept) < 64 {
				kept[name] = value
			}
		}
	}
	if event.Payload, err = json.Marshal(kept); err != nil {
		return Event{}, nil, err
	}
	body, err = json.Marshal(event)
	return event, body, err
}

func decodeJSON(data []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	err := decoder.Decode(&value)
	return value, err
}

// shorten copies a decoded JSON value with every text longer than limit cut.
func shorten(value any, limit int) any {
	switch value := value.(type) {
	case string:
		return shortenText(value, limit)
	case []any:
		items := make([]any, len(value))
		for i, item := range value {
			items[i] = shorten(item, limit)
		}
		return items
	case map[string]any:
		fields := make(map[string]any, len(value))
		for name, field := range value {
			fields[name] = shorten(field, limit)
		}
		return fields
	}
	return value
}

// shortenText cuts a text at a character. A tool's outcome is itself a JSON
// document in a text: its own texts are cut, so a client still parses it.
func shortenText(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	if text[0] == '{' && json.Valid([]byte(text)) {
		if inner, err := decodeJSON([]byte(text)); err == nil {
			for within := limit; within >= minShortenedText/4; within /= 2 {
				if data, err := json.Marshal(shorten(inner, within)); err == nil && len(data) <= limit {
					return string(data)
				}
			}
		}
	}
	keep := limit
	for keep > 0 && !utf8.RuneStart(text[keep]) {
		keep--
	}
	return text[:keep] + cutMark(len(text)-keep)
}

func cutMark(missing int) string {
	return fmt.Sprintf("… [AXLR left %d bytes out of this event]", missing)
}
