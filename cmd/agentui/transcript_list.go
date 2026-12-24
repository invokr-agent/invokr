package agentui

import (
	"slices"
	"strconv"

	"github.com/antonikliment/tuikit"
	"github.com/invokr-agent/invokr/capability/approval"
	"github.com/invokr-agent/invokr/constants"
	"github.com/invokr-agent/invokr/surface/ui"
)

// transcriptItem adapts Invokr's messages to tuikit's windowed list.
type transcriptItem struct {
	id     string
	rev    int
	render func(int) string
}

func (i transcriptItem) ID() string              { return i.id }
func (i transcriptItem) Revision() int           { return i.rev }
func (i transcriptItem) Render(width int) string { return i.render(width) }

func messageItemID(id uint64) string { return "message:" + strconv.FormatUint(id, 10) }

func (m *model) transcriptItems() []tuikit.ListItem {
	items := make([]tuikit.ListItem, 0, len(m.chatLog.messages)+2)
	items = append(items, transcriptItem{id: "intro", rev: boolRev(relayRunning.Load()), render: func(width int) string {
		return renderIntro(width, m.height)
	}})
	if len(m.chatLog.messages) == 0 {
		m.chat.Invalidate("start") // it names the current mode
		items = append(items, transcriptItem{id: "start", render: func(width int) string {
			return "\n" + ui.Invokr.Muted.Render(wrapText(m.startHints(), width)) + "\n"
		}})
	}
	var queued []approval.QueueItem
	if m.approvalQueue != nil {
		queued = m.approvalQueue.Snapshot()
	}
	for idx := range m.chatLog.messages {
		msg := &m.chatLog.messages[idx]
		msg.waiting = msg.toolID != "" && slices.ContainsFunc(queued, func(item approval.QueueItem) bool { return item.Pending.CallID == msg.toolID })
		id := messageItemID(msg.id)
		if msg.live() {
			m.chat.Invalidate(id)
		}
		rev := int(msg.version) * 2
		if idx == m.focusedMsg() {
			rev++
		}
		index := idx
		items = append(items, transcriptItem{id: id, rev: rev, render: func(width int) string {
			rendered := m.chatLog.renderMessage(index, width, m.spinner.View())
			if index == m.focusedMsg() {
				rendered = markFocused(rendered)
			}
			return "\n" + rendered + "\n"
		}})
	}
	m.chat.Invalidate("intro")
	m.chat.Invalidate("tail")
	items = append(items, transcriptItem{id: "tail", render: func(int) string { return "\n" + m.chatTail() + "\n" }})
	return items
}

// modeHints says what the agent does without asking. YOLO has its own banner.
var modeHints = map[approval.Mode]string{
	approval.Manual: "Manual mode: invokr asks before it edits files or runs commands that write.",
	approval.Auto:   "Auto mode: invokr edits files in this project without asking; it asks before network use and publishing.",
	approval.Plan:   "Plan mode: invokr reads and checks, and changes nothing.",
}

// startHints is what a new user needs to begin, shown until the first message.
func (m *model) startHints() string {
	hints := "Ask for a change, or try:  explain this project\n/  commands    @  attach a file or image    " + m.keys.Help.Help().Key + "  keys"
	if mode := modeHints[m.policy.Mode()]; mode != "" {
		hints += "\n" + mode + "  " + m.keys.CycleMode.Help().Key + " changes the mode"
	}
	if window := m.usage.ContextWindowTokens; window > 0 && window < constants.MinimumRecommendedContextWindowTokens {
		hints += "\nThe context window of " + formatTokensCompact(window) + " is below the recommended " + formatTokensCompact(constants.MinimumRecommendedContextWindowTokens) + ": long tasks are compacted more often."
	}
	return hints
}

func boolRev(b bool) int {
	if b {
		return 1
	}
	return 0
}
