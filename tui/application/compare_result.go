package application

// CompareResult is kmp_relate's reading, compact: the relations declared
// between the abouts, the proposals KMP makes from shared coordinates, and
// how many entries it read per about.
type CompareResult struct {
	Abouts    []string
	Declared  []MemoryRelation
	Proposals []MemoryRelation
	Facts     map[string]int
	// Summary is KMP's own count of what it related; Partial is true when
	// pages were left unread, so the panel does not conclude from a part.
	Summary string
	Partial bool
}
