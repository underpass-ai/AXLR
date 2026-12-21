package domain

// Entry types a listing reports. A symlink is reported, never followed.
const (
	EntryFile    = "file"
	EntryDir     = "dir"
	EntrySymlink = "symlink"
	EntryOther   = "other"
)

// ListEntry is one workspace entry; Size is meaningful for files only.
type ListEntry struct {
	Path string
	Type string
	Size int64
}

// UnenteredDir is a directory a recursive walk reached at its depth limit
// and did not enter although it holds entries. Before is how many matching
// entries the walk found ahead of it, which places it on a page.
type UnenteredDir struct {
	Path   string
	Before int
}

// ListResult holds the entries after Offset; More says another follows.
// Unentered holds the directories left at the depth limit from Offset on.
type ListResult struct {
	Entries      []ListEntry
	Offset       int
	More         bool
	LimitReached bool
	Unentered    []UnenteredDir
}
