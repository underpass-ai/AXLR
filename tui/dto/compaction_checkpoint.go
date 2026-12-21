package dto

// CompactionCheckpoint is the range of transcript messages, zero based,
// [from, until), that one checkpoint replaced in a cut request.
type CompactionCheckpoint struct {
	From  int `json:"from"`
	Until int `json:"until"`
}
