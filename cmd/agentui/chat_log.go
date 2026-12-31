package agentui

import (
	"cmp"
	"encoding/json"
	"fmt"
	"github.com/invokr-agent/invokr/capability/approval"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/invokr-agent/invokr/platform/events"
	"github.com/invokr-agent/invokr/platform/turn"
	"github.com/invokr-agent/invokr/surface/ui"
)

type toolStatus int

const (
	toolRunning toolStatus = iota
	toolDone
	toolFailed
)

type message struct {
	id, version uint64
	role, text  string
	streaming   bool
	retries     int // stream retries a retry notice line counts

	// meta (role == "assistant") is the provenance line under the answer:
	// model, elapsed, tokens.
	meta responseMeta

	// tool fields (role == "tool"): a single block keyed by toolID that mutates
	// in place from running -> done/failed.
	toolID, toolName, toolArgs string
	toolStatus                 toolStatus
	restored                   bool // rebuilt from a saved session on resume
	waiting                    bool // its approval is in the queue
	// toolProgressLine is the latest incremental status a running tool
	// reported (EventToolProgress); shown beside the live elapsed.
	toolProgressLine    string
	toolStartedAt       time.Time
	toolDuration        time.Duration
	toolBytes           int
	toolCode, toolError string
	// toolDiff is the unified diff of an applied edit, rendered under the tool
	// line so ordinary edits are visible without an approval prompt.
	toolDiff string
	// editFile is an applied edit's whole file before and after, so its diff
	// numbers lines by their place in the file: as the tool reported it, or else
	// rebuilt from the call. Empty when that failed too; the diff then falls back
	// to the patch fragments.
	editFile patchSection
	// toolOutput is the recorded result as the model saw it (capped upstream).
	// Per-tool renderers show a tail of it collapsed, all of it expanded.
	toolOutput string
	// expanded marks a settled block the user unfolded to its full recorded
	// result. It survives streaming updates because the block mutates in place.
	expanded bool
}

// live reports whether the message still changes frame to frame — a streaming
// answer or a running tool block (whose spinner and elapsed tick).
func (m message) live() bool {
	return m.streaming || (m.role == "tool" && m.text == "" && m.toolStatus == toolRunning)
}

// chatLog owns the chat transcript: user/assistant/tool/help/error messages,
// including the tool-event state machine that mutates a running tool block in
// place as it completes rather than appending a new line per event. The
// model composes chatLog's messages with intro/sending/queue/help chrome in a
// windowed MemoList, which owns scrolling and the render cache.
type chatLog struct {
	messages []message
	// recordedTools retains request events even when progress display drops blocks.
	recordedTools []message
	nextID        uint64
	toolProgress  progressMode
}

func newChatLog(toolProgress progressMode) chatLog { return chatLog{toolProgress: toolProgress} }

func (c *chatLog) Append(msg message) {
	c.nextID, msg.id = c.nextID+1, c.nextID+1
	c.messages = append(c.messages, msg)
}

// insertAboveRunning places an approval decision just above the running block
// of the tool it decides, so it reads before that tool's output rather than
// after it; with no such block it is appended.
func (c *chatLog) insertAboveRunning(tool string, msg message, diff *approval.FileDiff) {
	i := slices.IndexFunc(c.messages, func(m message) bool {
		return m.role == "tool" && m.toolName == tool && m.toolStatus == toolRunning
	})
	if i < 0 {
		c.Append(msg)
		return
	}
	if diff != nil { // kept so the settled block shows the change that was approved
		c.messages[i].editFile = patchSection{path: diff.Path, before: diff.Before, after: diff.After}
	}
	c.nextID, msg.id = c.nextID+1, c.nextID+1
	c.messages = slices.Insert(c.messages, i, msg)
}

// appendTranscript replays a saved message the way the live turn looked: the
// turn's tool calls as settled blocks (collapsed), then the answer text alone.
// The history ledger stays behind Alt+R; failure details and outcome counts
// are bookkeeping for the model, not transcript.
func (c *chatLog) appendTranscript(item turn.TranscriptMessage) {
	if item.Role == "assistant" {
		for _, call := range item.ExecutionEvidence {
			c.Append(savedToolBlock(call))
		}
		if item.Interrupted {
			c.Append(message{role: "tool", text: "⏹ interrupted before an answer"})
			return
		}
	}
	if item.Role != "assistant" || strings.TrimSpace(item.Text) != "" {
		c.Append(message{role: item.Role, text: item.Text})
	}
}

// savedToolBlock is a settled tool block rebuilt from a call's saved evidence.
// Results are not kept on disk, so there is nothing to unfold.
func savedToolBlock(call turn.ExecutionEvidence) message {
	msg := message{role: "tool", toolID: call.CallID, toolName: call.Tool, toolStatus: toolDone, toolCode: call.Code, toolArgs: call.Arguments, restored: true}
	if call.Command != "" {
		args, _ := json.Marshal(map[string]string{"command": call.Command})
		msg.toolArgs = string(args)
	}
	if call.Outcome != "completed" {
		msg.toolStatus = toolFailed
	}
	return msg
}

func (c *chatLog) toolRunning() bool {
	return slices.ContainsFunc(c.messages, func(m message) bool { return m.role == "tool" && m.text == "" && m.toolStatus == toolRunning })
}

func (c *chatLog) Len() int { return len(c.messages) }

// Last returns a pointer to the last message, or nil if the log is empty.
func (c *chatLog) Last() *message {
	if len(c.messages) == 0 {
		return nil
	}
	return &c.messages[len(c.messages)-1]
}

// ApplyEvent updates the chat with a tool/notice/assistant-delta event,
// mutating the matching block in place (keyed by tool-call ID) rather than
// appending a new line per event.
func (c *chatLog) ApplyEvent(ev events.Event) {
	if c.applyAssistantDelta(ev) || c.applyTextEvent(ev) {
		return
	}
	if ev.Type == events.EventAudit {
		c.setFileChange(ev.Audit)
		return
	}
	if ev.Tool == nil {
		return
	}
	t := *ev.Tool
	if ev.Type == events.EventToolProgress {
		c.setToolProgress(t)
		return
	}
	if ev.Type == events.EventToolStarted {
		started := ev.Timestamp
		if started.IsZero() {
			started = time.Now()
		}
		c.Append(message{role: "tool", toolID: t.ID, toolName: t.Name,
			toolArgs: t.Arguments, toolStatus: toolRunning, toolStartedAt: started})
		c.recordedTools = append(c.recordedTools, c.messages[len(c.messages)-1])
		return
	}

	idx := c.finishToolMessage(t, ev.Type == events.EventToolFailed)
	settled := c.messages[idx]
	// Keep only evidence fields; full tool output stays in the transcript owner.
	settled.toolOutput, settled.toolDiff, settled.toolError = "", "", ""
	settled.editFile = patchSection{}
	if prior := slices.IndexFunc(c.recordedTools, func(m message) bool { return m.id == settled.id }); prior >= 0 {
		c.recordedTools[prior] = settled
	} else {
		c.recordedTools = append(c.recordedTools, settled)
	}

	switch c.toolProgress {
	case progressOff:
		// Drop the finished block; slices.Delete clears the freed tail.
		c.messages = slices.Delete(c.messages, idx, idx+1)
	case progressNew:
		// ponytail: collapse repeats — drop earlier finished blocks of the same
		// tool, keeping the latest. Not strictly consecutive-only; good enough.
		c.dropFinishedToolBlocks(t.Name, idx)
	}
}

// setFileChange keeps what a running edit really did to its file, for the diff
// of the settled block.
func (c *chatLog) setFileChange(audit *events.AuditPayload) {
	if audit == nil || audit.Change == nil || len(audit.Paths) == 0 {
		return
	}
	if i := c.findToolMessage(audit.Change.CallID); i >= 0 {
		c.messages[i].editFile = patchSection{path: audit.Paths[0], before: audit.Change.Before, after: audit.Change.After}
	}
}

// setToolProgress matches call IDs, falling back to names for legacy events.
func (c *chatLog) setToolProgress(t events.ToolPayload) {
	for i := len(c.messages) - 1; i >= 0; i-- {
		if c.messages[i].toolStatus == toolRunning && c.messages[i].toolName == t.Name && (t.ID == "" || c.messages[i].toolID == t.ID) {
			c.messages[i].toolProgressLine = t.Progress
			c.messages[i].version++
			return
		}
	}
}

// finishToolMessage settles the block for a completed/failed tool call,
// mutating the running block in place when one exists, and returns its index.
func (c *chatLog) finishToolMessage(t events.ToolPayload, failed bool) int {
	msg := message{
		role: "tool", toolID: t.ID, toolName: t.Name, toolArgs: t.Arguments,
		toolStatus: toolDone, toolDuration: t.Duration, toolBytes: t.OutputBytes,
		toolCode: t.Code, toolError: t.Error, toolOutput: t.Output,
	}
	if failed {
		msg.toolStatus = toolFailed
	}
	idx := c.findToolMessage(t.ID)
	if idx >= 0 {
		// Keep the started event's name/args: some emitters omit them on completion.
		prev := c.messages[idx]
		msg.toolStartedAt, msg.toolName, msg.toolArgs, msg.expanded = prev.toolStartedAt, prev.toolName, prev.toolArgs, prev.expanded
		msg.id, msg.version, msg.editFile = prev.id, prev.version+1, prev.editFile
	}
	if msg.toolStatus == toolDone && t.Code == "" {
		// A flagged result may not have applied, so it gets no diff.
		msg.toolDiff = cmp.Or(appliedPatchDiff(msg.toolName, msg.toolArgs),
			editedFileDiff(msg.toolName, msg.toolArgs))
		// The reported or approved before/after, when there was one, is the whole
		// truth: a full-file write cannot be undone back to its old text afterwards.
		if msg.toolDiff != "" {
			msg.editFile = cmp.Or(msg.editFile, editedFile(msg.toolName, msg.toolArgs))
		}
	} else {
		msg.editFile = patchSection{}
	}
	if idx < 0 {
		// No running block to update (e.g. event arrived out of order); append one.
		c.Append(msg)
		return len(c.messages) - 1
	}
	c.messages[idx] = msg
	return idx
}

func (c *chatLog) applyAssistantDelta(ev events.Event) bool {
	if ev.Type != events.EventAssistantDelta || ev.Delta == nil {
		return false
	}
	if last := c.Last(); last != nil && last.role == "assistant" && last.streaming {
		last.text += ev.Delta.Text
		last.version++
	} else {
		c.Append(message{role: "assistant", text: ev.Delta.Text, streaming: true})
	}
	return true
}

func (c *chatLog) findToolMessage(id string) int {
	for i := len(c.messages) - 1; i >= 0; i-- {
		m := c.messages[i]
		if id != "" && m.role == "tool" && m.toolID == id && m.toolStatus == toolRunning {
			return i
		}
	}
	return -1
}

func (c *chatLog) dropFinishedToolBlocks(name string, keepIdx int) {
	i := -1
	c.messages = slices.DeleteFunc(c.messages, func(msg message) bool {
		i++
		return i != keepIdx && msg.role == "tool" && msg.toolName == name && msg.toolStatus != toolRunning
	})
}

// renderMessage renders one message; MemoList owns the viewport render memo.
func (c *chatLog) renderMessage(i, width int, spinnerFrame string) string {
	var mb strings.Builder
	writeMessage(&mb, c.messages[i], width, spinnerFrame)
	return mb.String()
}

func (m message) foldable() bool {
	return m.role == "reasoning" || m.role == "tool" && m.text == "" && m.toolStatus != toolRunning
}

// historyView is the Alt+R breakdown laid out at whatever width the overlay
// gives it, so rows stay one line and re-flow on resize.
func (c *chatLog) historyView(prefix string, start uint64, failures []turn.ToolOutcome, evidence []turn.ExecutionEvidence) func(int) string {
	// Built once per width: the overlay calls this on every frame it is open.
	lastWidth, last := -1, ""
	return func(width int) string {
		if width != lastWidth {
			lastWidth, last = width, prefix+c.executionHistory(start, failures, evidence, width)
		}
		return last
	}
}

// executionHistory renders one row per call, needs-a-look calls first and
// identical neighbours collapsed with a count. "(stale)" is dropped: every row
// comes from the same finished turn, so it would repeat on all of them.
func (c *chatLog) executionHistory(start uint64, failures []turn.ToolOutcome, evidence []turn.ExecutionEvidence, width int) string {
	// A failed call is in both lists: the evidence row carries the call, the
	// failure its reason (first line only; the rest is format help). ToolOutcome
	// has no call ID, so a tool's reasons join its failed rows in order. A reason
	// with no row left to join gets a row of its own.
	var rows []string
	reasons := map[string][]string{}
	for _, failure := range failures {
		detail, _, _ := strings.Cut(failure.Detail, "\n")
		reasons[failure.Tool] = append(reasons[failure.Tool], cmp.Or(detail, failure.Kind))
	}
	settled := slices.Clone(evidence)
	// Needs-a-look calls first, the rest in the order they ran.
	slices.SortStableFunc(settled, func(a, b turn.ExecutionEvidence) int {
		_, aState := recordedGlyph(a)
		_, bState := recordedGlyph(b)
		return cmp.Compare(bState, aState)
	})
	var prevKey string
	count := 0
	for _, item := range settled {
		target := cmp.Or(c.callTarget(start, item, width), "arguments unavailable")
		outcome := recordedOutcome(item)
		if pending := reasons[item.Tool]; item.Outcome != "completed" && len(pending) > 0 {
			outcome, reasons[item.Tool] = outcome+": "+pending[0], pending[1:]
		}
		key := item.Tool + "\x1f" + target + "\x1f" + outcome
		if key == prevKey {
			count++
		} else {
			count = 1
			rows = append(rows, "")
			prevKey = key
		}
		// Re-rendered rather than marked up afterwards: renderToolLineWidth pads
		// to the width it is given, so the count cannot push the row wider.
		glyph, state := recordedGlyph(item)
		if count > 1 {
			outcome += fmt.Sprintf(" ×%d", count)
		}
		rows[len(rows)-1] = renderToolLineWidth(glyph, item.Tool, target, outcome, state, width)
	}
	for _, failure := range failures {
		for _, reason := range reasons[failure.Tool] {
			rows = append([]string{renderToolLineWidth(glyphFail, failure.Tool, reason, failure.Kind, toolFailed, width)}, rows...)
		}
		delete(reasons, failure.Tool)
	}
	if len(rows) == 0 {
		return "No tool calls recorded for this request"
	}
	return ansi.Truncate(historyHeader, width, "…") + "\n" + strings.Join(rows, "\n")
}

const historyHeader = "Execution history — what ran in this turn; it does not prove that the task is done"

// recordedGlyph marks and colours a row the way the transcript blocks do:
// anything that did not complete reads as a failure.
func recordedGlyph(item turn.ExecutionEvidence) (string, toolStatus) {
	switch item.Outcome {
	case "completed":
		return glyphOK, toolDone
	case "incomplete":
		return glyphRun, toolFailed // the call never settled; it is not a verdict
	default:
		return glyphFail, toolFailed
	}
}

// recordedOutcome is the row's right column: what the call ended as, plus its
// reason and exit codes when the ledger has them.
func recordedOutcome(item turn.ExecutionEvidence) string {
	out := cmp.Or(item.Outcome, "unknown")
	// An exit code already names the failure, so a code that only restates it
	// ("exit 2", "exit_1") is dropped.
	if item.Code != "" && item.Code != item.Outcome && (item.ExitCode == nil || !strings.HasPrefix(item.Code, "exit")) {
		out += " " + item.Code
	}
	if item.ExitCode != nil {
		out += fmt.Sprintf(" exit=%d", *item.ExitCode)
	}
	return out
}

// callTarget is the row's target: the ledger's command when it carries one,
// otherwise the call's own recorded arguments. Arguments are only read for a
// call ID recorded after start, so a reused ID cannot lend an earlier request's
// path to this row.
func (c *chatLog) callTarget(start uint64, item turn.ExecutionEvidence, width int) string {
	if item.Command != "" {
		return oneLine(item.Command)
	}
	for _, msg := range c.recordedTools {
		if msg.id <= start || item.CallID == "" || msg.role != "tool" || msg.toolID != item.CallID {
			continue
		}
		// The row's own chrome -- glyph, icon, verb column, chip padding, outcome
		// column -- takes the rest, so a preview is bounded to what the row shows.
		return oneLine(primaryArgLimit(msg.toolName, msg.toolArgs, max(toolPreviewMax, width-30)))
	}
	return ""
}

// oneLine flattens a row target: whitespace runs become one space, and the
// escaped quotes of arguments that did not parse as JSON read as plain quotes.
func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(s, `\"`, `"`)), " ")
}

// observedEvidence is UI-only fallback when a failed/canceled runner returns
// no ledger. It describes drained events; a running call remains incomplete.
func (c *chatLog) observedEvidence(start uint64) []turn.ExecutionEvidence {
	var observed []turn.ExecutionEvidence
	for _, msg := range c.recordedTools {
		if msg.id <= start {
			continue
		}
		item := turn.ExecutionEvidence{CallID: msg.toolID, Tool: msg.toolName, Code: msg.toolCode, Outcome: "incomplete"}
		switch msg.toolStatus {
		case toolDone:
			item.Outcome = "completed"
			if msg.toolCode != "" {
				item.Outcome = "flagged"
			}
		case toolFailed:
			item.Outcome = "failed"
		}
		observed = append(observed, item)
	}
	return observed
}

func markFocused(rendered string) string {
	lines := strings.SplitN(rendered, "\n", 2)
	lines[0] += " " + ui.Invokr.Warn.Bold(true).Render("◀")
	return strings.Join(lines, "\n")
}

// answerIndent aligns an answer under the accent bar of the user turn above it.
const answerIndent = "  "

// indentBlock prefixes every line of text with indent, leaving an empty block
// empty so it does not become a line of trailing spaces.
func indentBlock(text, indent string) string {
	if text == "" {
		return ""
	}
	return indent + strings.ReplaceAll(text, "\n", "\n"+indent)
}

func writeMessage(b *strings.Builder, msg message, width int, spinnerFrame string) {
	width = max(20, width)
	switch msg.role {
	case "user":
		// The design marks a user turn with an accent bar rather than a divider,
		// so consecutive turns read as separate without chrome between them.
		bar := ui.Invokr.Accent.Render("› ")
		indent := strings.Repeat(" ", 4)
		b.WriteString(bar + ui.Invokr.Accent.Render(strings.ReplaceAll(wrapText(msg.text, width-4), "\n", "\n"+indent)))
	case "assistant":
		// The design indents an answer under the accent bar of the turn it
		// answers, which is what makes a user line and its response read as one
		// group rather than as two unrelated blocks.
		body := width - len(answerIndent)
		if msg.streaming {
			b.WriteString(indentBlock(renderPartialMarkdown(msg.text, body), answerIndent))
			return
		}
		b.WriteString(indentBlock(renderResponse(msg.text, msg.meta, body), answerIndent))
	case "tool":
		if msg.text == "" {
			b.WriteString(renderToolBlock(msg, spinnerFrame, width))
			return
		}
		// Non-block tool lines are invokr's own notices (approval decisions,
		// mode changes, command feedback): a marker and their own colour keep
		// them apart from both the model's thinking and its answer.
		style := ui.Invokr.Notice
		if strings.HasPrefix(msg.text, "approval denied") {
			style = ui.Invokr.Danger
		}
		b.WriteString(style.Render("• " + strings.ReplaceAll(wrapText(msg.text, width-2), "\n", "\n  ")))
	case "reasoning":
		b.WriteString(renderThinkingBlock(msg.text, width, msg.expanded))
	case "error":
		b.WriteString(ui.Invokr.Danger.Render("error: ") + wrapText(msg.text, width-7))
	}
}

// applyTextEvent handles the reasoning and notice events, which carry text
// rather than a tool block.
func (c *chatLog) applyTextEvent(ev events.Event) bool {
	switch {
	case ev.Type == events.EventReasoning && ev.Reasoning != nil:
		c.appendReasoning(ev.Reasoning.Text)
	case ev.Type == events.EventNotice && ev.Notice != nil:
		c.appendNotice(ev.Notice.Text)
	case ev.Type == events.EventSteered && ev.Notice != nil:
		c.Append(message{role: "user", text: ev.Notice.Text})
	default:
		return false
	}
	return true
}

func (c *chatLog) appendNotice(text string) {
	if text == events.StreamRetryNotice {
		c.noteStreamRetry()
		return
	}
	if strings.HasPrefix(text, events.LengthLimitNotice) {
		c.dropPartialReply()
		if last := c.Last(); last != nil && last.role == "tool" && strings.HasPrefix(last.text, events.LengthLimitNotice) {
			c.messages = c.messages[:len(c.messages)-1] // the new line counts the old one
		}
	}
	c.appendAboveReply(message{role: "tool", text: text})
}

// appendReasoning adds a step's reasoning in full. It arrives once the reply is
// complete, so on a final turn it goes above the answer already streamed.
func (c *chatLog) appendReasoning(text string) {
	c.appendAboveReply(message{role: "reasoning", text: strings.TrimSpace(text)})
}

// appendAboveReply keeps a reply that is still streaming last, and so in one piece.
func (c *chatLog) appendAboveReply(msg message) {
	c.Append(msg)
	if n := len(c.messages); n > 1 && c.messages[n-2].role == "assistant" && c.messages[n-2].streaming {
		c.messages[n-2], c.messages[n-1] = c.messages[n-1], c.messages[n-2]
	}
}

// noteStreamRetry handles a reply stream that was cut short and re-issued: the
// partial reply is dropped, since the retry streams a fresh one, and a single
// line counts the retries instead of one line per attempt.
func (c *chatLog) noteStreamRetry() {
	c.dropPartialReply()
	if last := c.Last(); last != nil && last.role == "tool" && strings.HasPrefix(last.text, streamRetryLine) {
		last.retries++
		last.text = fmt.Sprintf("%s (%d)", streamRetryLine, last.retries)
		last.version++
		return
	}
	c.Append(message{role: "tool", text: streamRetryLine, retries: 1})
}

// keepCutReply keeps the last reply the output limit cut short: the closing
// message was streamed behind it and would replace it.
func (c *chatLog) keepCutReply(closing string) {
	last := c.Last()
	if last == nil || last.role != "assistant" || !last.streaming {
		return
	}
	cut, ok := strings.CutSuffix(last.text, closing)
	if cut = strings.TrimSpace(cut); ok && cut != "" && !strings.Contains(closing, cut) {
		last.text, last.streaming = cut, false
		last.version++
	}
}

func (c *chatLog) dropPartialReply() {
	if last := c.Last(); last != nil && last.role == "assistant" && last.streaming {
		c.messages = c.messages[:len(c.messages)-1]
	}
}

const streamRetryLine = "reply cut off · retrying"

// renderThinkingBlock sets reasoning behind a gutter and a "thinking" label, so
// in a long turn the narration between tool calls is never mistaken for the
// answer, which keeps the plain indent.
func renderThinkingBlock(text string, width int, expanded bool) string {
	// The gutter belongs to the thinking itself: drawn in the frame colour it
	// reads as panel chrome, unconnected to the reasoning it wraps.
	gutter := ui.Invokr.Thinking.Render(thinkingGutter)
	body := max(10, width-len(answerIndent)-len([]rune(thinkingGutter)))
	lines := thinkingLines(strings.TrimSpace(text), body)
	// Long thinking folds like tool output: a few lines, then a count that
	// alt+x or a click on the label expands.
	if hidden := len(lines) - thinkingPreviewLines; hidden > 0 && !expanded {
		lines = append(lines[:thinkingPreviewLines:thinkingPreviewLines], ui.Invokr.Thinking.Render("▸ "+moreLines(hidden)))
	}
	for i, line := range lines {
		lines[i] = answerIndent + gutter + line
	}
	return answerIndent + ui.Invokr.Muted.Render("thinking") + "\n" + strings.Join(lines, "\n")
}

// thinkingLines lays reasoning out as markdown, then dims it as one block —
// except fenced code, which keeps chroma's colours pulled toward the panel ground
// so a diff or a snippet inside thinking still reads as code.
func thinkingLines(text string, body int) []string {
	var out []string
	for _, segment := range splitFenced(text) {
		if segment.code {
			// Same size cap settled code uses: a megabyte of fenced text stays
			// plain muted rather than being lexed on every frame.
			file := codeFileFor(segment.language)
			if len(segment.text) > maxCodeBytes {
				file = ""
			}
			out = append(out, cappedLines(strings.TrimRight(segment.text, "\n"), body, 0,
				codeStyle(file, true))...)
			continue
		}
		// Blank lines between paragraphs are dropped: the gutter already sets
		// the block apart, and a folded preview should spend its rows on text.
		for _, line := range strings.Split(ansi.Strip(renderMarkdown(segment.text, body)), "\n") {
			if strings.TrimSpace(line) != "" {
				out = append(out, ui.Invokr.Thinking.Render(line))
			}
		}
	}
	return out
}

// thinkingSegment is one run of reasoning: prose, or fenced code with the
// language its fence named.
type thinkingSegment struct {
	code     bool
	language string
	text     string
}

// splitFenced cuts fenced code out of reasoning markdown. A fence opens on up to
// three spaces of indent plus ``` or ~~~, and closes on the same marker; an
// unterminated fence runs to the end of the text, which is how a truncated
// reasoning block still reads as code.
func splitFenced(text string) []thinkingSegment {
	var segments []thinkingSegment
	open, language := "", ""
	for _, line := range strings.Split(text, "\n") {
		marker, info := fenceMarker(line)
		if open != "" && marker == open {
			open = ""
			continue
		}
		if open == "" && marker != "" {
			open, language = marker, info
			continue
		}
		inCode := open != ""
		if !inCode {
			language = ""
		}
		segments = appendThinkingLine(segments, inCode, language, line)
	}
	return segments
}

func appendThinkingLine(segments []thinkingSegment, code bool, language, line string) []thinkingSegment {
	if len(segments) > 0 && segments[len(segments)-1].code == code {
		segments[len(segments)-1].text += line + "\n"
		return segments
	}
	return append(segments, thinkingSegment{code: code, language: language, text: line + "\n"})
}

// fenceMarker returns a fence's marker and its info string, or two empty strings
// for a prose line.
func fenceMarker(line string) (string, string) {
	body := strings.TrimLeft(line, " \t")
	if len(line)-len(body) > 3 {
		return "", ""
	}
	for _, marker := range []string{"```", "~~~"} {
		if !strings.HasPrefix(body, marker) {
			continue
		}
		fields := strings.Fields(strings.TrimPrefix(body, marker))
		if len(fields) == 0 {
			return marker, ""
		}
		return marker, fields[0]
	}
	return "", ""
}

const thinkingGutter = "│ "

const thinkingPreviewLines = 4
