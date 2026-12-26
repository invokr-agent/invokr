package agentui

import (
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/invokr-agent/invokr/capability/approval"
)

// A decision key needs quiet before it: panelSettle after a change of the panel
// or a key, textSettle after text and after the panel moved to another request
// by itself.
const (
	panelSettle = 300 * time.Millisecond
	textSettle  = time.Second
	// answerHold is how long a letter waits for more text before it decides.
	// Shorter than panelSettle, so a series of answers needs no longer pauses.
	answerHold = 250 * time.Millisecond
)

// heldKey is a decision letter that may turn out to be the start of a text.
type heldKey struct{ key tea.KeyPressMsg }

// approvalPanel holds the batch-approval-queue paging state: which item is
// selected and whether its details are expanded. It has no knowledge of the
// queue itself — callers pass the current queue length in.
type approvalPanel struct {
	cursor       int // index of selected item (0-based); clamped to [0, len-1]
	expanded     bool
	detailOffset int
	rows         int // of details that fit, set when the panel is drawn
	// selected is the ID of the request on screen, the only one a decision key
	// may answer. Empty until one has been drawn.
	selected   string
	drawn      []string  // the IDs of all requests in the panel
	quietUntil time.Time // when the next decision key counts
	settled    bool      // the key being handled came after enough quiet
	keyed      bool      // a key was pressed since selected appeared
	answered   bool      // the user decided selected, so the next one is expected
	tooEarly   bool      // the last key was a decision that did not count
	held       *heldKey  // decides after answerHold, nil if none
	typing     bool      // text goes to the input box: more of it followed held
	now        func() time.Time
}

// Press notes a key press of any kind. A decision key that comes too early is
// part of a text.
func (p *approvalPanel) Press(msg tea.KeyPressMsg, decision bool) {
	text := msg.Text != "" || msg.Code == tea.KeyEnter
	p.settled, p.keyed = !p.now().Before(p.quietUntil), true
	p.tooEarly = decision && !p.settled
	if text && (!decision || !p.settled) {
		p.wait(textSettle)
	}
	p.wait(panelSettle)
}

func (p *approvalPanel) wait(quiet time.Duration) {
	if until := p.now().Add(quiet); until.After(p.quietUntil) {
		p.quietUntil = until
	}
}

// Show picks the request to draw: the one on screen for as long as it is
// queued, then the one that took its place. Until a key is pressed it gives way
// to an earlier call of the same step that arrives after it.
func (p *approvalPanel) Show(items []approval.QueueItem) {
	ids := make([]string, len(items))
	for i, item := range items {
		ids[i] = item.Pending.ID
	}
	_, shown := p.Shown(items)
	p.Clamp(len(items))
	next := p.cursor
	if shown && !p.keyed {
		at := slices.IndexFunc(items[:next], func(item approval.QueueItem) bool {
			return item.Pending.Step == items[next].Pending.Step && !slices.Contains(p.drawn, item.Pending.ID)
		})
		if at >= 0 {
			next = at
		}
	}
	typing, dropped := p.now().Before(p.quietUntil), false
	if !slices.Equal(ids, p.drawn) {
		p.held, dropped = nil, p.held != nil // it was meant for what stood there before
		p.drawn = ids
		p.wait(panelSettle)
	}
	if ids[next] != p.selected {
		if p.selected != "" && !p.answered {
			p.wait(textSettle)
		}
		p.cursor, p.selected, p.keyed, p.answered = next, ids[next], false, false
		p.tooEarly = false
		p.typing = p.typing && typing
		p.Collapse()
	}
	if dropped {
		p.tooEarly = true
	}
}

// Shown finds the request on screen in items, false once it was decided.
func (p *approvalPanel) Shown(items []approval.QueueItem) (approval.Request, bool) {
	at := slices.IndexFunc(items, func(item approval.QueueItem) bool { return item.Pending.ID == p.selected })
	if at < 0 {
		return approval.Request{}, false
	}
	p.cursor = at
	return items[at].Pending.Request, true
}

// Move selects a neighbour of the request on screen.
func (p *approvalPanel) Move(delta int, items []approval.QueueItem) {
	if next := p.cursor + delta; next >= 0 && next < len(items) {
		p.cursor, p.selected = next, items[next].Pending.ID
		p.Collapse()
	}
}

func (p *approvalPanel) Toggle() { p.expanded, p.detailOffset = !p.expanded, 0 }

func (p *approvalPanel) Collapse() { p.expanded, p.detailOffset = false, 0 }

func (p *approvalPanel) Scroll(delta, total int) {
	maxOffset := max(0, total-p.rows)
	p.detailOffset = min(max(0, p.detailOffset+delta), maxOffset)
}

func (p *approvalPanel) ScrollToBottom(total int) {
	p.detailOffset = max(0, total-p.rows)
}

// Clamp keeps the cursor within [0, n-1], resetting to 0 when the queue is
// empty. Call after the underlying queue shrinks (decisions, denials).
func (p *approvalPanel) Clamp(n int) { p.cursor = max(0, min(p.cursor, n-1)) }

func (p *approvalPanel) Reset() {
	p.cursor, p.selected, p.drawn = 0, "", nil
	p.Collapse()
}
