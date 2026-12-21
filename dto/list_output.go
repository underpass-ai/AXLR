package dto

type ListEntryOutput struct {
	Path string `json:"path"`
	Type string `json:"type"`
	Size *int64 `json:"size,omitempty"`
}

// ListOutput is a page of a listing. DepthLimited says the walk reached
// max_depth with directories it did not enter; DirsNotEntered names them
// (at most a capped number, DirsNotEnteredMore counting the rest), as
// NextOffset says the entries continue. Truncated is about pages only.
type ListOutput struct {
	Entries            []ListEntryOutput `json:"entries"`
	NextOffset         int               `json:"next_offset,omitempty"`
	Truncated          bool              `json:"truncated"`
	LimitReached       bool              `json:"limit_reached,omitempty"`
	DepthLimited       bool              `json:"depth_limited,omitempty"`
	DirsNotEntered     []string          `json:"dirs_not_entered,omitempty"`
	DirsNotEnteredMore int               `json:"dirs_not_entered_more,omitempty"`
}
