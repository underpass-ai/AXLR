package runtime

import (
	"encoding/json"
	"math"

	"github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/dto"
)

func (m ResponseMapper) searchOutput(v domain.SearchResult) dto.SearchOutput {
	out := dto.SearchOutput{Matches: make([]dto.SearchMatchOutput, 0, len(v.Matches)), FilesScanned: v.FilesScanned, FilesSkipped: v.FilesSkipped, LimitReached: v.LimitReached}
	sizes := make([]int, 0, len(v.Matches))
	for _, match := range v.Matches {
		item := dto.SearchMatchOutput{Path: match.Path, Line: match.Line, Column: match.Column, Text: match.Text, Before: match.Before, After: match.After, Truncated: match.Truncated}
		out.Matches = append(out.Matches, item)
		sizes = append(sizes, encodedBytes(item))
	}
	kept := m.fit(encodedBytes(dto.SearchOutput{Matches: []dto.SearchMatchOutput{}, FilesScanned: v.FilesScanned, FilesSkipped: v.FilesSkipped, NextOffset: math.MaxInt, Truncated: true, LimitReached: v.LimitReached}), sizes)
	out.Matches = out.Matches[:kept]
	out.NextOffset = nextOffset(v.Offset, kept, len(sizes), v.More)
	out.Truncated = out.NextOffset != 0 || v.LimitReached
	return out
}

func (m ResponseMapper) listOutput(v domain.ListResult) dto.ListOutput {
	out := dto.ListOutput{Entries: make([]dto.ListEntryOutput, 0, len(v.Entries)), LimitReached: v.LimitReached}
	sizes := make([]int, 0, len(v.Entries))
	for _, entry := range v.Entries {
		item := dto.ListEntryOutput{Path: entry.Path, Type: entry.Type}
		if entry.Type == domain.EntryFile {
			size := entry.Size
			item.Size = &size
		}
		out.Entries = append(out.Entries, item)
		sizes = append(sizes, encodedBytes(item))
	}
	// The envelope counts every directory the walk found, a bound on the
	// ones this page keeps.
	envelope := dto.ListOutput{Entries: []dto.ListEntryOutput{}, NextOffset: math.MaxInt, Truncated: true, LimitReached: v.LimitReached}
	envelope.DepthLimited, envelope.DirsNotEntered, envelope.DirsNotEnteredMore = unentered(v.Unentered, func(domain.UnenteredDir) bool { return true })
	kept := m.fit(encodedBytes(envelope), sizes)
	out.Entries = out.Entries[:kept]
	out.NextOffset = nextOffset(v.Offset, kept, len(sizes), v.More)
	out.Truncated = out.NextOffset != 0 || v.LimitReached
	// A directory belongs to the page that holds the entry after it, so
	// the next page, starting at NextOffset, names the rest once; the last
	// page also names those after its last entry.
	end := v.Offset + kept
	out.DepthLimited, out.DirsNotEntered, out.DirsNotEnteredMore = unentered(v.Unentered, func(d domain.UnenteredDir) bool { return out.NextOffset == 0 || d.Before < end })
	return out
}

// unentered is a page's depth report over the directories that on keeps:
// at most maxUnenteredDirs of them named, and how many more.
func unentered(dirs []domain.UnenteredDir, on func(domain.UnenteredDir) bool) (bool, []string, int) {
	var names []string
	more := 0
	for _, d := range dirs {
		switch {
		case !on(d):
		case len(names) < maxUnenteredDirs:
			names = append(names, d.Path)
		default:
			more++
		}
	}
	return len(names) > 0, names, more
}

// fit is how many leading items, of the given encoded sizes, fit in
// ListingBytes after the page's envelope of base bytes; one always does, so
// paging never stalls on an item larger than the limit.
func (m ResponseMapper) fit(base int, sizes []int) int {
	if m.ListingBytes <= 0 {
		return len(sizes)
	}
	total := base
	for i, size := range sizes {
		total += size + 1 // the separating comma
		if total > m.ListingBytes && i > 0 {
			return i
		}
	}
	return len(sizes)
}

// nextOffset is where the following page starts, or 0 when none follows.
func nextOffset(offset, kept, found int, more bool) int {
	if kept < found || more {
		return offset + kept
	}
	return 0
}

func encodedBytes(v any) int {
	b, _ := json.Marshal(v)
	return len(b)
}
