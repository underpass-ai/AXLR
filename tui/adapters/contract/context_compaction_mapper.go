package contract

import (
	"github.com/underpass-ai/AXLR/tui/domain"
	"github.com/underpass-ai/AXLR/tui/dto"
)

// ContextCompaction is the wire form of a cut; its list of shortened
// results is never null.
func ContextCompaction(c domain.ContextCompaction) dto.ContextCompaction {
	out := dto.ContextCompaction{
		Request: c.Request, BytesBefore: c.BytesBefore, BytesAfter: c.BytesAfter,
		TokensBefore: c.TokensBefore, TokensAfter: c.TokensAfter, CapTokens: c.Cap,
		Shortened: make([]dto.CompactedResult, 0, len(c.Shortened)), ShortenedCount: c.ShortenedCount,
		Folded: c.Folded,
	}
	for _, result := range c.Shortened {
		out.Shortened = append(out.Shortened, dto.CompactedResult{Call: string(result.Call), Tool: string(result.Tool)})
	}
	if c.CheckpointUntil > 0 {
		out.Checkpoint = &dto.CompactionCheckpoint{From: c.CheckpointFrom, Until: c.CheckpointUntil}
	}
	return out
}
