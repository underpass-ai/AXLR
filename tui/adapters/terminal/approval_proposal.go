package terminal

import (
	"encoding/json"
	"strings"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// proposalView is the card's other view of a write: its diff against the
// proposal of the same file that was refused earlier in the turn. own are
// the card's rows, which P goes back to.
type proposalView struct {
	own, diff []transcriptRow
	shown     bool
}

// offered reports whether the card has the comparison to show.
func (v proposalView) offered() bool { return len(v.diff) > 0 }

// describeProposal adds to a write's card what the model did to an earlier
// refused call: which fields it corrected (issue #325) or, when it sent the
// file again, whether the content is the refused one and the diff between
// both, which P shows (issue #326). It only informs: the keys, the checks
// and the diff against the disk stay as they are.
func (m *AppModel) describeProposal(p domain.PendingTool) {
	state := m.Header.State
	if correction, ok := state.Corrections[p.Call.ID]; ok {
		m.Approval.Details.prependRow(m.Theme.Tf("approval.corrected", strings.Join(correction.Fields(), ", ")))
		return
	}
	before, ok := state.RefusedProposal(p.Call.ID)
	if !ok {
		return
	}
	var call struct {
		Path    string  `json:"path"`
		Content *string `json:"content"`
	}
	if json.Unmarshal(p.Call.Arguments.Bytes(), &call) != nil || call.Content == nil {
		return
	}
	after := *call.Content
	if before == after {
		m.Approval.Details.prependRow(m.Theme.T("approval.proposalSame"))
		return
	}
	m.Approval.Details.prependRow(m.Theme.Tf("approval.proposalChanged", textLines(before), textLines(after), len(before), len(after)))
	if !domain.ChangePreviewFits(before) || !domain.ChangePreviewFits(after) {
		return
	}
	change := domain.FileChange{Path: root.RelativePath(call.Path), Before: root.Text(before), After: root.Text(after)}
	diff, ok := changeResultRows(change, m.Theme)
	if !ok || len(diff) < 2 {
		return
	}
	preview := previewChange(change)
	rows := []transcriptRow{
		{Text: "── " + call.Path + " · " + m.Theme.T("approval.proposalTitle") + " ──", Kind: transcriptRowSpeaker},
		{Text: m.Theme.Tf("approval.proposalDiff", preview.Added, preview.Removed), Kind: transcriptRowConsole},
	}
	body := diff[1:] // changeResultRows names the path first
	if hidden := len(body) - writePreviewLines; hidden > 0 {
		body = append(body[:writePreviewLines:writePreviewLines], transcriptRow{Text: m.Theme.Tn("approval.moreLines", hidden, hidden), Kind: transcriptRowPlain})
	}
	m.Approval.proposal = proposalView{own: m.Approval.Details.rows, diff: append(rows, body...)}
}

// toggleProposal switches the card between the call and its comparison.
func (m *AppModel) toggleProposal() {
	view := &m.Approval.proposal
	if !view.offered() {
		return
	}
	view.shown = !view.shown
	rows := view.own
	if view.shown {
		rows = view.diff
	}
	m.Approval.Details.setRows(rows)
	m.sizeApproval()
	m.Approval.Details.Viewport.GotoTop()
}

// prependRow puts a console line before a card's details.
func (t *Transcript) prependRow(text string) {
	rows := t.rows
	if len(rows) == 0 {
		// Details set as plain text, such as a command, have no rows.
		for _, line := range strings.Split(t.Text(), "\n") {
			rows = append(rows, transcriptRow{Text: line, Kind: transcriptRowPlain})
		}
	}
	t.setRows(append([]transcriptRow{{Text: text, Kind: transcriptRowConsole}}, rows...))
	t.Viewport.GotoTop()
}

// textLines counts a text's lines; a last line without a newline is one.
func textLines(text string) int {
	lines := strings.Count(text, "\n")
	if text != "" && !strings.HasSuffix(text, "\n") {
		lines++
	}
	return lines
}
