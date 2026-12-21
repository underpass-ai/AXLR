package domain

// ListCommand lists the entries under Scope down to Depth levels (1 is the
// directory's own entries). Offset entries are skipped; MaxVisits bounds
// the walk. Recursive says Depth is a limit the walk may cut, so the
// directories left at it are reported; a plain listing is one level by
// request.
type ListCommand struct {
	Scope      ScopePath
	Glob       NameGlob
	Depth      int
	Recursive  bool
	MaxEntries int
	Offset     int
	MaxBytes   ByteLimit
	MaxVisits  int
}
