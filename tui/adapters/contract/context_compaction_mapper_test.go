package contract

import (
	"encoding/json"
	"testing"

	"github.com/underpass-ai/AXLR/tui/domain"
)

// A cut's wire form names what it shortened, with an empty list rather
// than null, and its checkpoint only when it made one.
func TestContextCompactionWire(t *testing.T) {
	bare, _ := json.Marshal(ContextCompaction(domain.ContextCompaction{BytesBefore: 9, BytesAfter: 4, TokensBefore: 3, TokensAfter: 1, Cap: 2, Folded: true}))
	if string(bare) != `{"bytes_before":9,"bytes_after":4,"tokens_before":3,"tokens_after":1,"cap_tokens":2,"shortened":[],"shortened_count":0,"folded":true}` {
		t.Fatalf("%s", bare)
	}
	full, _ := json.Marshal(ContextCompaction(domain.ContextCompaction{Request: 21, Shortened: []domain.CompactedResult{{Call: "read-1", Tool: "local_read"}}, ShortenedCount: 3, CheckpointFrom: 1, CheckpointUntil: 40}))
	if string(full) != `{"request":21,"bytes_before":0,"bytes_after":0,"tokens_before":0,"tokens_after":0,"cap_tokens":0,"shortened":[{"call_id":"read-1","tool":"local_read"}],"shortened_count":3,"checkpoint":{"from":1,"until":40}}` {
		t.Fatalf("%s", full)
	}
}
