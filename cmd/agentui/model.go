package agentui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/invokr-agent/invokr/capability/approval"
	"github.com/invokr-agent/invokr/clients"
	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/platform/turn"
	"github.com/invokr-agent/invokr/surface/ui"
	inference "github.com/rivt-ai/go-inference-router"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/antonikliment/tuikit"
	"github.com/charmbracelet/x/ansi"
)

type model struct {
	inputKey, inputView string // memo of inputArea: a frame measures the box and then draws it
	ctx                 context.Context
	session             turn.Session
	historyDB           turn.PromptHistory
	logPanel            logPanel
	logView             bool
	toolEvents          *toolEventQueue
	approvalQueue       *approval.ApprovalQueue
	commands            CommandBackend
	policy              *approval.Policy
	grants              *approval.Store
	approvals           approvalPanel
	chatLog             chatLog
	statusline          statusline
	selection           tuikit.Selection
	mouseMode           mouseMode
	// copiedChars sizes the copy notice, copiedAt times it out. Both are only
	// read while the selection that produced them is still on screen.
	copiedChars int
	copiedAt    time.Time
	// frame is the last composed view, kept so a selection can be copied out
	// of exactly what was on screen when the drag ended.
	frame      string
	completion completion
	// The four list overlays that take the input area's place; at most one is
	// open at a time (see inputArea).
	modelPicker, skillPicker, palette listPicker
	// overlay is the modal popup drawn over the finished frame.
	overlay    tuikit.Overlay
	usagePanel usagePanel
	toolDialog toolDialog
	// toolSuggested keeps each offer of a toolbox tool to once per session.
	toolSuggested map[string]bool
	settings      settingsPanel
	chat          tuikit.MemoList
	help          help.Model
	input         textarea.Model
	// images are attached to the next submitted prompt.
	images     []inference.ContentBlock
	spinner    spinner.Model
	keys       keyMap
	history    []string
	historyPos int
	// lastPrompt is what /retry replays; draft is the half-typed line the
	// history walk displaced, and browsing says the walk is in progress.
	lastPrompt, draft                           string
	recordInterrupted                           func(sessionID string, prompts ...string)
	steeredTurn                                 []string // taken by the turn in flight
	browsing, sending, userScrolled, compacting bool
	// queued holds messages Enter submitted while a turn was in flight: they
	// render dimmed above the input with a count, go out in order when the turn
	// ends, and up-arrow on an empty input pulls the newest back for editing.
	queued []string
	// cancelSend stops the turn in flight; stopping marks that the cancel was
	// deliberate, so the response path renders a stop notice, not an error.
	cancelSend context.CancelFunc
	sentAt     time.Time
	// heardAt is when the turn last showed signs of life (sent, or any
	// streamed/tool event), so a silent server can be told from a busy one.
	heardAt         time.Time
	compactingAt    time.Time
	stopping        bool
	sendOnStop      bool // esc stopped a compaction: the queue goes out next
	recorded        func(width int) string
	recordedWarning string
	turnStart       uint64
	quitArmed       time.Time
	usage           turn.TokenUsage
	hasUsage        bool
	resumed         bool // an earlier conversation is loaded; its size is unknown until a reply
	notify          notifier
	lastPending     int
	// focusMode is the transcript-focus (fold) mode; focusMsg is the message
	// index its cursor sits on.
	focusMode     bool
	focusMsg      int
	hideHints     bool
	prefsPath     string
	width, height int
	err           error
}

// runningSpinner is the design's running-state glyph (panels 07 and 08 both
// draw "◐"), turned into a four-frame rotation. spinner.Line's "|/-\" reads as
// ASCII filler next to the ✓/✕ outcome glyphs.
var runningSpinner = spinner.Spinner{
	Frames: []string{"◐", "◓", "◑", "◒"},
	FPS:    time.Second / 8,
}

type progressMode int

const (
	progressAll progressMode = iota // show every tool block (default)
	progressNew                     // collapse repeats of the same tool
	progressOff                     // show running spinners only, drop finished
)

// ponytail: env knob instead of full config/flag plumbing. Promote to a CLI flag
// if it needs to be discoverable.
func progressModeFromEnv() progressMode {
	mode, _ := parseMode[progressMode](progressModeNames, strings.ToLower(config.Env("INVOKR_TOOL_PROGRESS")))
	return mode
}

type responseMsg struct {
	evidence []turn.ExecutionEvidence
	text     string
	usage    turn.TokenUsage
	failures []turn.ToolOutcome
	err      error
}

type historySavedMsg struct {
	err error
}

type toolEventsReadyMsg struct{}

// The prompt after a paste is bounded: every key redraws all of it.
const (
	maxDraftLines = 2000
	maxDraftChars = 100_000
)

// relayChangedMsg repaints the header after agent-relay starts or stops; any
// message repaints, so update needs no case for it.
type relayChangedMsg struct{}

func newModelWithCommands(ctx context.Context, session turn.Session, commands CommandBackend, toolEvents *toolEventQueue, approvalQueue *approval.ApprovalQueue, logs LogSource, logView bool, promptHistory turn.PromptHistory, initialHistory []string) *model {
	keys := defaultKeyMap(logView && logs != nil)
	input := textarea.New()
	input.Placeholder = "ask anything"
	input.CharLimit = 0
	input.ShowLineNumbers = false
	input.DynamicHeight = true
	input.MinHeight = 1
	input.MaxHeight = 6
	input.MaxContentHeight = math.MaxInt // at its limit the textarea drops the end of a paste without a word
	input.KeyMap.InsertNewline = keys.Newline
	input.SetWidth(96)
	input.Focus()

	chat := tuikit.NewMemoList()

	m := &model{
		ctx:           ctx,
		session:       session,
		historyDB:     promptHistory,
		logPanel:      newLogPanel(logs),
		logView:       logView,
		toolEvents:    toolEvents,
		toolSuggested: map[string]bool{},
		approvalQueue: approvalQueue,
		approvals:     approvalPanel{now: time.Now},
		commands:      commands,
		policy:        approval.NewPolicy(approval.Manual, false),
		chatLog:       newChatLog(progressModeFromEnv()),
		statusline:    newStatusline(),
		overlay:       tuikit.NewOverlay(ui.Invokr.Palette),
		chat:          chat,
		help:          help.New(),
		input:         input,
		spinner:       spinner.New(spinner.WithSpinner(runningSpinner)),
		keys:          keys,
		history:       append([]string(nil), initialHistory...),
		historyPos:    -1,
		width:         96,
		height:        24,
	}
	if approvalQueue != nil && approvalQueue.Policy != nil {
		m.policy = approvalQueue.Policy
	}
	m.adoptSessionWindow()
	m.applyTheme()
	return m
}

// applyTheme pushes the current palette into the bubbles components, which cache
// styles by value. Called at construction and again whenever the terminal
// reports its background color.
func (m *model) applyTheme() {
	m.inputView = "" // the box is drawn in theme colours
	// Only the cursor's row carries the caret; the other rows of a multi-line
	// draft are blank, the way a shell's continuation prompt reads.
	// The textarea asks for a prompt once per displayed row, top down, and
	// finding the cursor's row is linear in the draft, so it is worked out on
	// the first row of each render and reused: per-row it made typing into a
	// long draft quadratic (seconds per keystroke past ~1,000 characters).
	cursorRow := 0
	m.input.SetPromptFunc(2, func(info textarea.PromptInfo) string {
		if info.LineNumber == 0 {
			cursorRow = cursorDisplayRow(m.input)
		}
		if info.LineNumber != cursorRow {
			return ""
		}
		return renderPrompt()
	})
	inputStyles := m.input.Styles()
	inputStyles.Focused.Prompt, inputStyles.Blurred.Prompt = ui.Invokr.Frame, ui.Invokr.Frame
	inputStyles.Focused.Text, inputStyles.Blurred.Text = ui.Invokr.Text, ui.Invokr.Text
	inputStyles.Focused.Placeholder, inputStyles.Blurred.Placeholder = ui.Invokr.Muted, ui.Invokr.Muted
	inputStyles.Cursor.Color, inputStyles.Cursor.Blink = ui.Invokr.Palette.Brand, false
	// bubbles paints the cursor row with a filled background by default, which
	// reads as a gray bar across the whole width. The box drawn in inputArea is
	// what marks the input instead.
	inputStyles.Focused.CursorLine, inputStyles.Blurred.CursorLine = lipgloss.NewStyle(), lipgloss.NewStyle()
	m.input.SetStyles(inputStyles)

	m.help.Styles.ShortKey, m.help.Styles.FullKey = ui.Invokr.Accent, ui.Invokr.Accent
	m.help.Styles.ShortDesc, m.help.Styles.FullDesc = ui.Invokr.Muted, ui.Invokr.Muted
	m.help.Styles.ShortSeparator, m.help.Styles.FullSeparator = ui.Invokr.Frame, ui.Invokr.Frame

	m.spinner.Style = ui.Invokr.Info
	m.overlay.Theme = ui.Invokr.Palette

	// The markdown renderer captures the palette when it is built, and the
	// streamer caches what it has already drawn, so both have to be replaced
	// rather than told about the change. MemoList's render cache drops too.
	resetMarkdown()
	m.chat.InvalidateAll()
}

// savePrefs writes every preference the TUI remembers, so saving one does not
// drop another.
func (m *model) savePrefs() {
	savePrefs(m.prefsPath, prefs{
		HideHints:   m.hideHints,
		SyntaxTheme: syntaxTheme,
		Theme:       theme.picked,
		MouseMode:   m.mouseMode.String(),
		NotifyMode:  m.notify.mode.String(),
	})
}

func (m *model) Init() tea.Cmd { return tea.RequestBackgroundColor }

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if toggle, ok := msg.(toolToggleMsg); ok {
		m.updateToolToggle(toggle)
		return m, nil
	}
	if held, ok := msg.(*heldKey); ok {
		return m.updateHeldKey(held)
	}
	if paste, ok := msg.(tea.PasteMsg); ok {
		if cmd, handled := m.updateModalPaste(paste); handled {
			return m, cmd
		}
	}
	if updated, cmd, ok := m.updateImageMsg(msg); ok {
		return updated, cmd
	}
	if paste, ok := msg.(tea.PasteMsg); ok && m.refuseLongPaste(paste) {
		return m, nil
	}
	if note, ok := msg.(shareNoteMsg); ok {
		m.chatLog.Append(message{role: "error", text: note.text})
		return m, nil
	}
	// huh's own messages (field focus, blink) come back through here, so an
	// open settings form sees every non-key message as well as the model.
	if _, isCompaction := msg.(compactionMsg); isCompaction {
		return m.updateCompaction()
	}
	if _, isKey := msg.(tea.KeyPressMsg); m.settings.open && !isKey {
		cmd := m.updateSettings(msg)
		updated, next := m.update(msg)
		return updated, tea.Batch(cmd, next)
	}
	return m.update(msg)
}

// updateModalPaste gives a paste to whatever owns the keys: left alone it lands
// unseen on the draft behind it, and an image path would attach to a turn that
// cannot run yet. The settings form and a picker's filter take it; an approval,
// a popup and the log view swallow it like any stray key.
func (m *model) updateModalPaste(msg tea.PasteMsg) (tea.Cmd, bool) {
	if m.settings.open {
		return m.updateSettings(msg), true
	}
	if m.pendingApprovals() > 0 || m.overlay.IsOpen() || m.logPanel.mode == modeLogs {
		return nil, true
	}
	for _, picker := range []*listPicker{&m.modelPicker, &m.skillPicker, &m.palette} {
		if picker.open {
			picker.paste(msg.Content)
			return nil, true
		}
	}
	return nil, false
}

func (m *model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		return m.updateWindowSize(msg)
	case tea.BackgroundColorMsg:
		return m.updateBackgroundColor(msg)
	case tea.KeyPressMsg:
		return m.updateKey(msg)
	case tea.MouseWheelMsg, tea.MouseClickMsg, tea.MouseMotionMsg, tea.MouseReleaseMsg, copyNoticeExpiredMsg:
		return m.updatePointer(msg)
	case responseMsg:
		m.selection.Clear()
		return m.updateResponse(msg)
	case historySavedMsg:
		m.err = cmp.Or(msg.err, m.err)
		return m, nil
	case spinner.TickMsg:
		return m.updateSpinner(msg)
	case toolEventsReadyMsg:
		m.selection.Clear()
		return m.updateToolEvents()
	case modelListMsg:
		return m.handleModelListMsg(msg)
	case commandResultMsg:
		return m.updateCommandResult(msg)
	case skillPromptMsg, hubSkillsMsg:
		return m.updateSkillMsg(msg)
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
}

// refuseLongPaste keeps a paste the prompt has no room for out of it as a whole:
// a cut one looks complete.
func (m *model) refuseLongPaste(paste tea.PasteMsg) bool {
	lines := m.input.LineCount() + strings.Count(paste.Content, "\n") + strings.Count(paste.Content, "\r") - strings.Count(paste.Content, "\r\n")
	chars := m.input.Length() + utf8.RuneCountInString(paste.Content)
	if lines <= maxDraftLines && chars <= maxDraftChars {
		return false
	}
	m.commandMessage(fmt.Sprintf("not pasted: the prompt would have %d lines and %d characters, and it takes %d and %d. Save the text to a file and name it with @", lines, chars, maxDraftLines, maxDraftChars))
	return true
}

func (m *model) updateBackgroundColor(msg tea.BackgroundColorMsg) (tea.Model, tea.Cmd) {
	setTerminalGround(msg)
	name := savedTheme()
	if m.settings.open {
		name = *m.settings.fields[0][0].value // the theme list, maybe in a preview
	}
	m.showTheme(name)
	return m, nil
}

func (m *model) updateCommandResult(msg commandResultMsg) (tea.Model, tea.Cmd) {
	text := msg.text
	if msg.err != nil {
		text = "error: " + msg.err.Error()
	}
	m.commandMessage(text)
	m.syncChatViewport(true)
	return m, nil
}

func (m *model) updateWindowSize(msg tea.WindowSizeMsg) (tea.Model, tea.Cmd) {
	m.width, m.height = msg.Width, msg.Height
	box := inputBox(m.mainWidth())
	m.input.SetWidth(box.GetWidth() - box.GetHorizontalFrameSize()) // wider, and the box wraps the rows again
	m.help.SetWidth(max(20, m.mainWidth()))
	m.syncChatViewport(true)
	m.syncLogViewport()
	return m, nil
}

// updatePointer routes the mouse and the copy-notice tick. The wheel scrolls,
// a left drag selects, and both clear the highlight first: it is anchored to
// screen cells, not to the text it covered, so anything that moves the text
// takes it down. The tick only exists to repaint a stale notice away.
func (m *model) updatePointer(msg tea.Msg) (tea.Model, tea.Cmd) {
	if wheel, ok := msg.(tea.MouseWheelMsg); ok {
		m.selection.Clear()
		return m.updateMouseWheel(wheel)
	}
	cmd, _ := m.updateMouse(msg)
	return m, cmd
}

// updateControlKey handles the keys that outrank the prompt: the readline pair
// (see updateReadlineKey) and the two things esc means before the prompt sees it:
// dropping a highlight, and interrupting a turn in flight. The highlight wins
// when both apply — losing a turn to a keystroke the user meant as "deselect"
// is the worse surprise, and a second esc still interrupts.
func (m *model) updateControlKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd, bool) {
	if updated, cmd, handled := m.updateReadlineKey(msg); handled {
		return updated, cmd, true
	}
	if !key.Matches(msg, m.keys.Interrupt) {
		return nil, nil, false
	}
	if !m.selection.Empty() {
		m.selection.Clear()
		return m, nil, true
	}
	if m.sending || m.compacting {
		// The queue line offers this esc as "stop and send" (see queuedArea).
		m.sendOnStop = !m.compactingAt.IsZero() && len(m.queued) > 0
		updated, cmd := m.handleInterrupt()
		return updated, cmd, true
	}
	return nil, nil, false
}

// updateReadlineKey handles the shell staples: ctrl+l redraws a garbled screen,
// and ctrl+d on an empty line is end-of-input — it quits through the same
// two-press path as ctrl+c. With text in the input ctrl+d stays the textarea's
// delete-forward.
func (m *model) updateReadlineKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd, bool) {
	switch {
	case key.Matches(msg, m.keys.Redraw):
		return m, tea.ClearScreen, true
	case key.Matches(msg, m.keys.CycleMode):
		m.cycleApprovalMode()
		return m, nil, true
	case key.Matches(msg, m.input.KeyMap.Paste):
		return m, clipboardImageCmd(msg), true
	case key.Matches(msg, m.keys.EOF) && m.input.Value() == "":
		updated, cmd := m.handleInterrupt()
		return updated, cmd, true
	}
	return nil, nil, false
}

func (m *model) updateKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	m.approvals.Press(msg, m.decides(msg))
	if key.Matches(msg, m.keys.Quit) {
		m.selection.Clear()
		return m.handleInterrupt()
	}

	if cmd, handled := m.updateModalKey(msg); handled {
		return m, cmd
	}
	if m.updateLogsModeKey(msg) {
		return m, nil
	}
	if updated, cmd, handled := m.updatePendingQueueKey(msg); handled {
		return updated, cmd
	}
	if handled, cmd := m.updateFoldOrPaletteKey(msg); handled {
		return m, cmd
	}
	if cmd, handled := m.updateOverlayKey(msg); handled {
		return m, cmd
	}
	if key.Matches(msg, m.keys.Recorded) {
		m.showRecorded()
		return m, nil
	}
	if updated, cmd, handled := m.updateControlKey(msg); handled {
		return updated, cmd
	}
	// Typing ends a selection, the way it does in an editor.
	m.selection.Clear()
	switch {
	case key.Matches(msg, m.keys.Submit):
		return m.submit()
	case key.Matches(msg, m.keys.Help):
		return m.showHelp()
	case m.updateHistoryKey(msg):
	default:
		m.stopBrowsing()
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	m.completion.refresh(m.input.Value())
	return m, cmd
}

// updateModalKey routes keys to the popup and the settings panel. Both are
// modal: while one is showing it owns every key but ctrl+c, including the esc
// that would otherwise deny approvals or interrupt a turn.
func (m *model) updateModalKey(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	if cmd, handled := m.updateToolDialogKey(msg); handled {
		return cmd, true
	}
	if cmd, handled := m.updateUsagePanelKey(msg); handled {
		return cmd, true
	}
	if m.overlay.Update(msg) {
		if !m.overlay.IsOpen() {
			// ctrl+h opens the popup and expands the footer block together, so
			// dismissing the popup has to take the block back down with it.
			m.help.ShowAll = false
			m.syncChatViewport(true)
		}
		return nil, true
	}
	return m.updateSettingsKey(msg)
}

// updateOverlayKey offers the key to whatever is layered over the transcript —
// the model picker, the completion popup, the view switch, the chat scroll —
// and reports whether one of them claimed it. Order is the stacking order: an
// open overlay gets first refusal on keys (esc especially) that would otherwise
// mean something to the main view. The modal popup is handled ahead of this,
// in updateKey.
// The skill picker is the one overlay whose choice starts async work, so this
// hands a tea.Cmd back alongside the consumed flag.
func (m *model) updateOverlayKey(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	if cmd, handled := m.updateSkillPickerKey(msg); handled {
		return cmd, true
	}
	if cmd := m.attachCompletedImage(msg); cmd != nil {
		return cmd, true
	}
	handled := m.updateModelPickerKey(msg) || m.updateCompletionKey(msg) || m.updateViewSwitchKey(msg) || m.updateChatViewportKey(msg)
	return nil, handled
}

// handleInterrupt implements the two-stage ctrl+c: while a turn is in flight
// (or the approval queue is non-empty) it cancels that work and stays open;
// only a press with nothing pending quits.
func (m *model) handleInterrupt() (tea.Model, tea.Cmd) {
	if m.pendingApprovals() > 0 {
		m.approvalQueue.DecideAll(approval.Decision{Approved: false, Reason: "interrupted by user"})
		m.chatLog.Append(message{role: "tool", text: "approval queue cleared"})
		m.approvals.Reset()
		if m.cancelSend != nil {
			m.stopping = true
			m.cancelSend()
		}
		m.syncChatViewport(true)
		return m, nil
	}
	if !m.sending && !m.compacting {
		// Idle: quitting takes two presses, so a stray ctrl+c doesn't kill the
		// session. The first arms the footer hint, a second within the window
		// exits.
		if time.Since(m.quitArmed) < quitConfirmWindow {
			return m, m.quitCmd()
		}
		m.quitArmed = time.Now()
		return m, nil
	}
	if m.cancelSend != nil {
		m.cancelSend()
	}
	// The in-flight Send will return context.Canceled and updateResponse
	// renders the stop notice; flag it so that path isn't shown as an error.
	m.stopping = true
	return m, nil
}

// updatePendingQueueKey routes a key to the approval queue while one is
// pending: the open dialog owns every key, printable text included, because
// inputArea locks the prompt for as long as it does, and half-owned input would
// let the user type into a box that is not
// listening. A line typed before the queue opened stays parked until the
// dialog closes; ctrl+c is taken ahead of this in updateKey, so interrupting
// a pending queue is unchanged.
func (m *model) updatePendingQueueKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd, bool) {
	if m.pendingApprovals() == 0 {
		return m, nil, false
	}
	// Enter would otherwise be swallowed here along with every other command
	// while approvals pend; /clear gets a short refusal instead of silence.
	if key.Matches(msg, m.keys.Submit) && strings.TrimSpace(m.input.Value()) == "/clear" {
		m.chatLog.Append(message{role: "tool", text: "approvals pending: decide them first"})
		m.input.Reset()
		m.syncChatViewport(true)
		return m, nil, true
	}
	if cmd, handled := m.updateTypedKey(msg); handled {
		return m, cmd, true
	}
	if !m.approvals.settled && m.decides(msg) {
		m.syncChatViewport(false)
		return m, nil, true
	}
	if msg.Text != "" && m.decides(msg) && !m.userScrolled {
		held := &heldKey{msg}
		m.approvals.held = held
		return m, tea.Tick(answerHold, func(time.Time) tea.Msg { return held }), true
	}
	return m.updateQueueKey(msg)
}

// updateTypedKey tells an answer from a text that starts with the same letter:
// a held letter with more text behind it goes to the input box with that text,
// and the request stays open.
func (m *model) updateTypedKey(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	p := &m.approvals
	var first tea.Cmd
	if held := p.held; held != nil {
		if msg.Text == held.key.Text || msg.Code == tea.KeyEnter {
			return nil, true // pressed twice or confirmed: still one answer
		}
		p.held = nil
		if msg.Text == "" {
			p.tooEarly = true
			return nil, false
		}
		p.typing, p.settled = true, false
		m.stopBrowsing()
		m.input, first = m.input.Update(held.key)
	}
	panelKey := m.decides(msg) || key.Matches(msg, m.keys.QueueUp, m.keys.QueueDown, m.keys.ExpandItem)
	if !p.typing || msg.Text == "" && msg.Code != tea.KeyBackspace || p.settled && panelKey {
		return nil, false
	}
	p.tooEarly = false
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	m.syncChatViewport(false)
	return tea.Batch(first, cmd), true
}

// updateHeldKey decides with a letter that no text followed.
func (m *model) updateHeldKey(held *heldKey) (tea.Model, tea.Cmd) {
	if held != m.approvals.held || m.pendingApprovals() == 0 {
		return m, nil
	}
	m.approvals.held, m.approvals.typing = nil, false
	quiet, pending := m.approvals.quietUntil, m.approvalQueue.Len()
	updated, cmd, _ := m.updateQueueKey(held.key)
	if m.approvalQueue.Len() < pending {
		m.approvals.quietUntil = quiet // the next answer waits from the key press, not from here
	}
	return updated, cmd
}

func (m *model) decides(msg tea.KeyPressMsg) bool {
	return m.pendingApprovals() > 0 && key.Matches(msg, m.keys.ApproveItem, m.keys.AlwaysAllow, m.keys.ApproveAll, m.keys.DenyItem, m.keys.DenyAll)
}

// updateQueueKey handles the approval queue's own keys, reporting whether it
// consumed the keypress. An unconsumed key falls through to the normal input
// handling in updateKey.
func (m *model) updateQueueKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd, bool) {
	items := m.approvalQueue.Snapshot()
	shown, ok := m.approvals.Shown(items)
	drawn := m.approvals.drawn // before the redraw in updateChatViewportKey
	if ok && m.updateApprovalDetailKey(msg, shown) {
		m.syncChatViewport(true)
		return m, nil, true
	}
	if m.updateChatViewportKey(msg) {
		return m, nil, true
	}
	if !ok || m.userScrolled { // not in view, or decided elsewhere: the key only brings the panel into view
		m.userScrolled = false
		m.approvals.wait(textSettle)
		m.syncChatViewport(true)
		return m, nil, true
	}
	switch {
	case key.Matches(msg, m.keys.QueueUp):
		m.approvals.Move(-1, items)
	case key.Matches(msg, m.keys.QueueDown):
		m.approvals.Move(1, items)
	case key.Matches(msg, m.keys.ExpandItem):
		m.approvals.Toggle()
	case key.Matches(msg, m.keys.ApproveItem, m.keys.DenyItem):
		updated, cmd := m.decideItem(shown, key.Matches(msg, m.keys.ApproveItem))
		return updated, cmd, true
	case key.Matches(msg, m.keys.AlwaysAllow):
		updated, cmd := m.alwaysAllow(shown)
		return updated, cmd, true
	case key.Matches(msg, m.keys.ApproveAll, m.keys.DenyAll):
		updated, cmd := m.decideAll(drawn, key.Matches(msg, m.keys.ApproveAll))
		return updated, cmd, true
	default:
		// The locked input box owns nothing, so the queue claims the rest of
		// the keyspace: a stray letter is neither a decision nor text the user
		// never meant to type.
		return m, nil, true
	}
	m.syncChatViewport(true)
	return m, nil, true
}

func (m *model) updateApprovalDetailKey(msg tea.KeyPressMsg, req approval.Request) bool {
	total := len(approvalDetailLines(req, m.mainWidth()-6)) // inside the panel box
	switch {
	case !m.approvals.expanded:
		return false
	case key.Matches(msg, m.keys.PageUp):
		m.approvals.Scroll(-m.approvals.rows, total)
	case key.Matches(msg, m.keys.PageDn):
		m.approvals.Scroll(m.approvals.rows, total)
	case key.Matches(msg, m.keys.Home):
		m.approvals.detailOffset = 0
	case key.Matches(msg, m.keys.End):
		m.approvals.ScrollToBottom(total)
	default:
		return false
	}
	return true
}

func (m *model) decideItem(req approval.Request, approved bool) (tea.Model, tea.Cmd) {
	decision, text := decisionOf(approved, "approval granted: "+req.Tool, "approval denied: "+req.Tool)
	m.approvalQueue.Decide(req.ID, decision)
	m.approvals.answered = true
	m.approvals.Collapse()
	var diff *approval.FileDiff
	if approved {
		diff = req.Diff
	}
	m.chatLog.insertAboveRunning(req.Tool, message{role: "tool", text: text}, diff)
	m.clampQueueCursor()
	m.syncChatViewport(true)
	return m, nil
}

// standingGrantHours is how long "a" stops the queue asking about a call. A
// day covers a working session without becoming an invisible permanent policy.
const standingGrantHours = 24

// alwaysAllow records a standing grant for the request and approves it, so "a" is one keystroke rather than y-then-/grants.
func (m *model) alwaysAllow(req approval.Request) (tea.Model, tea.Cmd) {
	if m.grants == nil {
		m.chatLog.Append(message{role: "tool", text: "standing grants are disabled"})
		m.syncChatViewport(true)
		return m, nil
	}
	pattern, err := grantPattern(req)
	if err == nil {
		_, err = m.grants.Add(approval.Grant{Tool: req.Tool, Tier: req.Tier, ArgPattern: pattern, Scope: approval.ScopeWorkspace,
			ExpiresAt: time.Now().Add(standingGrantHours * time.Hour), Reason: "always-allowed from the approval queue"})
	}
	if err != nil {
		m.chatLog.Append(message{role: "error", text: "cannot always-allow " + req.Tool + ": " + err.Error()})
		m.syncChatViewport(true)
		return m, nil
	}
	m.chatLog.Append(message{role: "tool", text: fmt.Sprintf("always allowing %s for %dh in this project: %s (/grants to revoke)", req.Tool, standingGrantHours, patternLabel(req.Tool, pattern))})
	return m.decideItem(req, true)
}

// grantPattern is the pattern "a" would grant, derived from the Subject (the
// only thing standing rules match on) rather than being it: `go test ./x`
// grants `go test *`. An error means "a" is not offered for this request.
func grantPattern(req approval.Request) (string, error) {
	if req.AlwaysAsk {
		return "", errors.New("always_ask tools are never offered \"always\"; approve with y")
	}
	// A tool that names its own grant pattern (an outside-read directory, a
	// push of one branch) is grantable even when it publishes.
	if req.GrantPattern != "" && !req.Protected {
		if req.GrantPattern == req.Subject && strings.Contains(req.Subject, "*") {
			return "", errors.New("a * in a name would allow other names too; approve once with y")
		}
		return req.GrantPattern, nil
	}
	if req.PolicyChecked && (req.Protected || req.Publishes) {
		return "", errors.New("this operation requires one-time approval; approve with y")
	}
	if req.Outside {
		return "", errors.New("too broad to grant (the root or home directory, or a folder with * in its name); approve once with y")
	}
	if req.SubjectIsPathList {
		return filePattern(req)
	}
	return derivedPattern(req)
}

// filePattern grants the one file the request shows. A pattern made of words, as
// for a command, would cover other files whose path begins the same.
func filePattern(req approval.Request) (string, error) {
	path := req.Subject
	if req.SubjectIsPathList {
		paths := req.Paths
		if len(paths) == 0 {
			paths = strings.Fields(req.Subject)
		}
		if len(paths) != 1 {
			return "", errors.New("\"always\" covers one file and this changes several; approve once with y")
		}
		path = paths[0]
	}
	pattern, ok := approval.ExactPattern(path)
	if !ok {
		return "", errors.New("a grant can't store this file name (it is very short or holds something like * & $ .. or non-ASCII text); approve once with y")
	}
	return pattern, nil
}

func derivedPattern(req approval.Request) (string, error) {
	pattern, ok := approval.DerivePattern(req.Subject)
	if strings.HasPrefix(req.Subject, "{") {
		if !ok {
			return "", errors.New(`these arguments hold something a grant can't store (such as * \ & $ | .. or non-ASCII text); approve once with y`)
		}
		return pattern, nil
	}
	if len(req.Paths) > 0 {
		return filePattern(req)
	}
	if approval.Compound(req.Subject) {
		return "", errors.New("a chained or piped command can't be always-allowed; approve once with y")
	}
	if !ok {
		return "", errors.New("no safe pattern for this command; approve once with y")
	}
	return pattern, nil
}

// decideAll answers the requests that were in the panel, not one that is queued
// but was never drawn.
func (m *model) decideAll(drawn []string, approved bool) (tea.Model, tea.Cmd) {
	what := fmt.Sprintf("all %d pending requests", len(drawn))
	if len(drawn) == 1 {
		what = "the pending request"
	}
	decision, text := decisionOf(approved, "approved "+what, "denied "+what)
	for _, id := range drawn {
		m.approvalQueue.Decide(id, decision)
	}
	m.chatLog.Append(message{role: "tool", text: text})
	m.approvals.Reset()
	m.syncChatViewport(true)
	return m, nil
}

// decisionOf pairs the decision handed to the queue with the transcript line
// that records it, which is all the approve and deny paths differ by.
func decisionOf(approved bool, granted, denied string) (approval.Decision, string) {
	if approved {
		return approval.Decision{Approved: true}, granted
	}
	return approval.Decision{Reason: "denied by user"}, denied
}

func (m *model) clampQueueCursor() {
	if m.approvalQueue == nil {
		return
	}
	m.approvals.Clamp(m.approvalQueue.Len())
}

func (m *model) pendingApprovals() int {
	if m.approvalQueue == nil {
		return 0
	}
	return m.approvalQueue.Len()
}

func (m *model) stopBrowsing() {
	if !m.browsing {
		return
	}
	m.browsing, m.historyPos, m.draft = false, -1, ""
}

func (m *model) updateResponse(msg responseMsg) (tea.Model, tea.Cmd) {
	m.drainToolEvents()
	if len(msg.evidence) == 0 {
		msg.evidence = m.chatLog.observedEvidence(m.turnStart)
	}
	m.sending = false
	m.compactingAt = time.Time{}
	if m.cancelSend != nil {
		m.cancelSend()
		m.cancelSend = nil
	}
	interrupted := m.stopping || errors.Is(msg.err, context.Canceled)
	switch {
	case interrupted:
		m.stopping = false
		m.chatLog.Append(message{role: "tool", text: "⏹ stopped"})
		m.saveInterrupted()
		m.recordedWarning = recordedHint("Interrupted", len(msg.evidence))
	case msg.err != nil:
		m.err = msg.err
		m.chatLog.Append(message{role: "error", text: clients.DescribeError(msg.err)})
		m.recordedWarning = recordedHint("Failed", len(msg.evidence))
	default:
		m.err = nil // an earlier turn's error is no reason to exit with one
		m.usage = msg.usage
		m.hasUsage = true
		m.chatLog.keepCutReply(msg.text)
		answer := message{role: "assistant", text: msg.text, meta: m.responseMeta(msg.usage)}
		if last := m.chatLog.Last(); last != nil && last.role == "assistant" && last.streaming {
			answer.id, answer.version = last.id, last.version+1
			*last = answer
		} else {
			m.chatLog.Append(answer)
		}
		m.recordedWarning = executionWarning(msg.failures, msg.evidence)
	}
	prefix := ""
	if interrupted {
		prefix = "Interrupted — incomplete\n"
	}
	m.recorded = m.chatLog.historyView(prefix, m.turnStart, msg.failures, msg.evidence)
	m.syncChatViewport(true)
	// Only a clean turn end hands the queue its next message: a stop or an
	// error leaves those messages queued until the user sends again.
	m.dropSteered()
	return m, tea.Batch(m.notify.turnDone(), m.notifyPendingCmd(), m.flushQueued(interrupted, msg.err))
}

// responseMeta assembles the provenance line for an answer that just landed.
// Nothing new is plumbed through the runner: the token count is already on the
// usage delta, and the elapsed time is the wall clock since the send started.
func (m *model) responseMeta(usage turn.TokenUsage) responseMeta {
	meta := responseMeta{tokens: usage.LatestCompletionTokens}
	if !m.sentAt.IsZero() {
		meta.elapsed = time.Since(m.sentAt)
	}
	meta.model = m.modelName()
	return meta
}

func (m *model) updateSpinner(msg spinner.TickMsg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	m.spinner, cmd = m.spinner.Update(msg)
	if m.sending {
		m.syncChatViewport(true)
		return m, tea.Batch(cmd, m.notifyPendingCmd())
	}
	return m, nil
}

func (m *model) updateToolEvents() (tea.Model, tea.Cmd) {
	m.drainToolEvents()
	m.syncChatViewport(true)
	if m.logPanel.enabled() {
		m.syncLogViewport()
	}
	return m, m.notifyPendingCmd()
}

func (m *model) drainToolEvents() {
	if m.toolEvents != nil {
		for _, ev := range m.toolEvents.Drain() {
			m.heardAt = time.Now()
			m.chatLog.ApplyEvent(ev)
			m.trackSteered(ev)
			m.trackCompaction(ev)
			m.trackUsage(ev)
			m.noteToolSuggestion(ev)
		}
	}
	m.clampQueueCursor()
}

func (m *model) View() tea.View {
	content := m.mainView()
	if m.logsAvailable() && m.logPanel.mode == modeLogs {
		content = m.logsView()
	}
	// The popup floats over the finished frame, so the transcript underneath is
	// left exactly as it was and no height math changes.
	if m.overlay.IsOpen() && m.overlay.Title() == "tools" && m.toolDialog.open {
		content = m.toolDialogView(content)
	} else {
		if m.overlay.IsOpen() {
			// The popup keeps clear of the input block, so it cannot cover the prompt.
			m.overlay.Align.ReserveBottom = lipgloss.Height(m.inputArea()) + lipgloss.Height(m.statusRow())
		}
		content = m.overlay.Render(content, m.width-m.frameInset(), m.height-m.frameInset()/2)
	}
	content = m.settingsView(content)
	// A YOLO session gets a rule round the whole UI: every call runs unprompted,
	// and that fact has to be obvious from anywhere in the transcript, where the
	// one banner row scrolls out of view. A prompting session gets no border at
	// all, so a framed screen means "unprompted" and nothing else. Drawn before
	// the banner is pinned, so the warning keeps the top screen row above it.
	if m.yoloFrame() {
		frame := ui.Invokr.YoloFrame
		// Top and sides only: the input box and status line close the screen
		// at the bottom, and a rule under them would read as a second box.
		content = lipgloss.NewStyle().Border(lipgloss.RoundedBorder(), true, true, false).BorderForeground(frame.GetForeground()).
			Height(m.height - lipgloss.Height(m.modeBanner())).Width(m.width).Render(content)
	}
	if banner := m.modeBanner(); banner != "" {
		content = banner + "\n" + content
	}
	// The frame is remembered unpainted: the highlight is decoration, and a
	// copy has to yield the text underneath it.
	m.frame = content
	content = m.selection.Paint(content, selectionStyle())
	// Alt screen keeps the whole UI inside a screen Bubble Tea owns. Inline
	// rendering only repaints the bottom terminal-height lines, so scrollback
	// showed pre-launch shell output and cropped older messages.
	v := tea.NewView(content)
	v.AltScreen = true
	v.BackgroundColor, v.ForegroundColor = ui.Invokr.Background, ui.Invokr.Foreground
	// Mouse tracking costs the terminal its own selection, so the drag is
	// handled here instead (see mouse.go) and the View tab's Mouse: off hands it
	// back.
	v.MouseMode = m.mouseMode.teaMode()
	return v
}

func (m *model) mainView() string {
	m.syncChatViewport(false)
	content := m.chat.Render(m.mainWidth(), m.chatVisibleLines())
	content += strings.Repeat("\n", max(0, m.chatVisibleLines()-strings.Count(content, "\n")-1))
	// The popup goes above the keys, not between them and the input: it is a
	// list of what you are typing, so it belongs next to the transcript, and
	// the keys stay put on the row above the prompt.
	if popup := m.completion.view(); popup != "" {
		content += "\n" + popup
	}
	if footer := m.footer(); footer != "" {
		content += "\n" + footer
	}
	content += "\n" + m.inputArea()
	content += "\n" + m.statusRow()
	if tabs := m.tabStrip(); tabs != "" {
		content = tabs + "\n" + content
	}
	return content
}

// inputArea is the bottom block: normally the prompt, or an open picker (/model,
// /skills, the palette) while one is showing. Both the view and the viewport
// height math go through here so the transcript never overlaps whichever one is
// showing.
func (m *model) inputArea() string {
	for _, picker := range []*listPicker{&m.modelPicker, &m.skillPicker, &m.palette} {
		if picker.open {
			return picker.view(m.mainWidth())
		}
	}
	// An open approval dialog dims the box and shows where the keys go instead
	// of a draft: the prompt is not listening (see updatePendingQueueKey), so
	// repainting the parked text would invite typing that goes nowhere.
	locked := ""
	if m.overlay.IsOpen() { // it takes every key, see updateModalKey
		locked = "esc closes the window above"
	} else if m.pendingApprovals() > 0 {
		locked = "answer the approval above"
	}
	if locked != "" {
		return inputBox(m.mainWidth()).BorderForeground(ui.Invokr.Palette.Muted).Render(ui.Invokr.Muted.Render(locked))
	}
	// The queue rides above the box: it is input that already got a verdict
	// (queued, not typed), so it belongs with the input it precedes. chatVisible
	// Lines counts these rows through inputArea, so the transcript gives the
	// space up instead of the queue drawing over it.
	queued := m.queuedArea()
	key := fmt.Sprint(m.input.Value(), m.input.Line(), m.input.Column(), m.mainWidth(), m.input.Height(), m.input.Focused(), queued)
	if key != m.inputKey || m.inputView == "" {
		m.inputKey, m.inputView = key, inputBox(m.mainWidth()).Render(m.input.View())
		if queued != "" {
			m.inputView = queued + "\n" + m.inputView
		}
	}
	return m.inputView
}

// queuedArea is the pending-message block: the count, then one dimmed line per
// queued message in send order, numbered from the one Enter sends next.
func (m *model) queuedArea() string {
	if len(m.queued) == 0 {
		return ""
	}
	// Fold newlines so a multi-line draft still reads as one entry.
	folded := make([]string, len(m.queued))
	for i, text := range m.queued {
		folded[i] = fmt.Sprintf("%d \u2981 %s", i+1, strings.ReplaceAll(text, "\n", " "))
	}
	// The whole block is muted: it is pending, not part of the transcript.
	when := "joins after the next tool call, or sent when this turn ends"
	if !m.compactingAt.IsZero() {
		when = "waits while the chat is compacted \u00b7 esc stops that and sends it now"
		if m.sending {
			when = "waits while the chat is compacted \u00b7 esc stops the turn and sends it now"
		}
	}
	return ui.Invokr.Muted.Render(fmt.Sprintf("%d queued \u00b7 %s\n%s", len(m.queued), when, strings.Join(folded, "\n")))
}

// inputBox frames the prompt in a rounded border. It replaces the filled
// cursor-line background bubbles draws by default: the border marks where input
// goes without painting a slab of color across the terminal.
func inputBox(width int) lipgloss.Style {
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(ui.Invokr.Palette.Brand).Padding(0, 1).Width(max(20, width-2))
}

// footer is the row above the input: the keybindings, or the one key that
// brings them back. The context readout used to share it; it sits on the
// statusline under the input now, where it is out of the way of the keys.
func (m *model) footer() string {
	hints := m.helpHint()
	if hints == "" || !m.hintsCollapsed() {
		return hints
	}
	// Collapsed, the hint is a single marker: it rides the right edge so it
	// reads as a corner affordance instead of a stray label under the chat.
	return joinEnds("", hints, m.mainWidth())
}

// joinEnds puts left against the left edge and right against the right edge of
// one row, and gives them a row each when they cannot share one.
func joinEnds(left, right string, width int) string {
	if right == "" {
		return left
	}
	gap := width - ansi.StringWidth(left) - ansi.StringWidth(right)
	if gap < 1 && left != "" {
		return left + "\n" + right
	}
	return left + strings.Repeat(" ", max(gap, 0)) + right
}

// hintsCollapsed reports whether the footer's hint cell is the one-key
// affordance rather than the full keybinding block or the quit confirmation.
func (m *model) hintsCollapsed() bool {
	return m.hideHints && !m.help.ShowAll && time.Since(m.quitArmed) >= quitConfirmWindow
}

// statusRow is the row under the input: where the agent is working on the
// left, how full the context window is on the right.
func (m *model) statusRow() string {
	width := m.mainWidth()
	m.statusline.running = m.runningProcesses()
	right, room := m.contextStatus(width), width
	if m.statusline.running > 0 && width >= compactHelpWidth {
		room -= ansi.StringWidth(right) + 1 // the count takes the last cell's place, not a second row
	}
	return joinEnds(m.statusline.view(m.modelName(), reasoningLabel(m.session), string(m.policy.Mode()), room), right, width)
}

// quitConfirmWindow is how long an armed ctrl+c stays armed before a second
// press means "quit" again rather than "confirm quit".
const quitConfirmWindow = 2 * time.Second

// helpHint is the footer's left cell: the full keybinding row, or a single
// affordance when there is no room for it (a narrow pane) or no appetite for it
// (ctrl+g). The affordance is never dropped entirely — a footer with no keys on
// it is one the user cannot get back out of.
func (m *model) helpHint() string {
	if time.Since(m.quitArmed) < quitConfirmWindow {
		return ui.Invokr.GradientText("press ctrl+c again to exit")
	}
	if m.recordedWarning == "" {
		return m.keyHints()
	}
	// The warning has its own line, so the key hints keep their full width;
	// with the hints hidden both fit on one.
	warning := m.recordedWarning
	if ansi.StringWidth(warning) > m.mainWidth() {
		warning = "! " + strings.TrimSpace(strings.SplitN(warning, " · ", 2)[0]) + " · Alt+R"
	}
	warning = ansi.Truncate(ui.Invokr.Warn.Render(warning), m.mainWidth(), "…")
	if m.hintsCollapsed() {
		return ansi.Truncate(warning+"  "+m.keyHints(), m.mainWidth(), "…")
	}
	return warning + "\n" + m.keyHints()
}

func (m *model) keyHints() string {
	if m.focusMode {
		return focusHint(m.keys)
	}
	// The copy notice lives as long as the highlight it belongs to: whatever
	// takes the selection down takes the message with it, so it never goes
	// stale and needs no timer.
	if m.copiedChars > 0 && !m.selection.Empty() && time.Since(m.copiedAt) < copyNoticeWindow {
		return ui.Invokr.GradientText(fmt.Sprintf("copy requested: %d chars · terminal must allow clipboard access · Mouse: off in the settings View tab for native selection", m.copiedChars))
	}
	if m.hideHints && !m.help.ShowAll {
		return hintAffordance(m.keys.ToggleHints, "show hints")
	}
	if m.mainWidth() < compactHelpWidth && !m.help.ShowAll {
		return hintAffordance(m.keys.Help, "help")
	}
	return strings.TrimSpace(m.help.View(m.keys))
}

func (m *model) saveInterrupted() {
	if id, ok := m.session.(turn.IdentifiedSession); ok && m.recordInterrupted != nil {
		m.recordInterrupted(id.SessionID(), append([]string{m.lastPrompt}, m.steeredTurn...)...)
	}
}

func (m *model) showRecorded() {
	// Titles are lowercase throughout, matching the overlay's own title row and
	// the "Alt+R for recorded calls" hint that points at it.
	// The footer notice points here, so opening the breakdown retires it for the
	// turn rather than repeating the same fact under the input.
	m.recordedWarning = ""
	view := m.recorded
	if view == nil {
		view = func(int) string { return "No tool calls recorded for this request" }
	}
	m.overlay.OpenFunc("recorded calls", view)
}

// executionWarning is the footer note after a turn whose calls did not all
// complete cleanly: errors, denials, failures, non-zero exits ("flagged") and
// unfinished calls, counted together in plain words. Alt+R has the breakdown.
// recordedHint points at the recorded calls of a turn that did not finish, or is
// empty when it made none.
func recordedHint(outcome string, calls int) string {
	if calls == 0 {
		return ""
	}
	return fmt.Sprintf("%s · %d recorded · Alt+R", outcome, calls)
}

func executionWarning(failures []turn.ToolOutcome, evidence []turn.ExecutionEvidence) string {
	// Each failed call is in both lists; the evidence is the fuller one.
	n, denied := 0, 0
	for _, item := range evidence {
		if item.Outcome != "completed" {
			n++
		}
		if item.Outcome == "denied" || item.Code == "denied" {
			denied++
		}
	}
	if len(evidence) == 0 {
		n = len(failures)
	}
	if n == 0 {
		return ""
	}
	calls := fmt.Sprintf("%d calls need", n)
	if n == 1 {
		calls = "1 call needs"
	}
	if denied > 0 { // a denial changes what happened, so it is named
		calls = fmt.Sprintf("%s a look (%d denied)", calls, denied)
	} else {
		calls += " a look"
	}
	return calls + " · Alt+R for recorded calls"
}

func (m *model) appendSavedTranscript(item turn.TranscriptMessage) {
	if item.Role == "assistant" {
		m.recorded = func(int) string { return "Historical call details unavailable" }
		if len(item.ExecutionEvidence) > 0 {
			m.recorded = m.chatLog.historyView("Historical — not current verification\n", m.chatLog.nextID, item.ToolCalls, item.ExecutionEvidence)
		}
	}
	m.chatLog.appendTranscript(item)
}

// setHideHints records the choice on disk as well as in the model: ctrl+g is a
// standing preference ("I know the keys"), not a per-session one, so it has to
// survive a restart.
func (m *model) setHideHints(hide bool) {
	if m.hideHints == hide {
		return
	}
	m.hideHints = hide
	m.savePrefs()
}

func hintAffordance(binding key.Binding, label string) string {
	// Warn is the theme's yellow: the collapsed footer is one key on an
	// otherwise empty row, and brand blue reads as decoration next to the
	// blue-bordered input right below it.
	return ui.Invokr.Warn.Render(binding.Help().Key) + " " + ui.Invokr.Muted.Render(label)
}

// adoptSessionWindow seeds the meter from the session: its provider window is
// known before any turn runs, so the readout starts at 0 / window. The provider
// probe answers asynchronously, so a window can arrive after the model was
// built; adoption is one-shot, and a turn's own usage outranks it.
func (m *model) adoptSessionWindow() {
	// A turn in flight publishes its own usage; polling the runner's lock from
	// View while it runs would contend with it every frame.
	if m.hasUsage || m.sending {
		return
	}
	usage, ok := sessionUsage(m.session)
	if ok && usage.ContextWindowTokens > 0 {
		m.usage, m.hasUsage = usage, true
	}
}

// contextStatus is the statusline's right cell, empty only until a turn has
// reported usage or the provider's window is known. It has no hide toggle: the
// readout is one cell on a row that already exists, not the two full rows above
// the input it used to occupy.
func (m *model) contextStatus(width int) string {
	if !m.compactingAt.IsZero() {
		return ui.Invokr.Muted.Render("compacting · " + formatDuration(time.Since(m.compactingAt)))
	}
	m.adoptSessionWindow()
	if !m.hasUsage {
		return ""
	}
	if m.resumed && m.usage.LatestPromptTokens == 0 {
		return ui.Invokr.Muted.Render("ctx ? / " + formatTokensCompact(m.usage.ContextWindowTokens))
	}
	return renderContextStatus(m.usage, width, warningThreshold(m.session), compactionThreshold(m.session, m.usage.ContextWindowTokens))
}

// approvalPanelView keeps the headline and the keys of the panel in the window:
// the diff, details and lists give way first, then the blank rows.
func (m *model) approvalPanelView(items []approval.QueueItem) string {
	p, room := &m.approvals, m.chatVisibleLines()-3 // the rows chatTail puts below the panel
	p.rows = approvalDetailHeight
	draw := func() (string, int) {
		panel := renderApprovalQueuePanel(items, p.cursor, p.expanded, p.detailOffset, p.rows, m.keys, m.help, m.mainWidth())
		return panel, lipgloss.Height(panel) - room
	}
	panel, over := draw()
	for over > 0 && p.rows > 2 {
		p.rows = max(2, p.rows-over)
		panel, over = draw()
	}
	return strings.Join(slices.DeleteFunc(strings.Split(panel, "\n"), func(row string) bool {
		if over <= 0 || strings.Trim(ansi.Strip(row), "│ ") != "" {
			return false
		}
		over--
		return true
	}), "\n")
}

func (m *model) chatTail() string {
	var b strings.Builder

	if m.sending {
		if m.pendingApprovals() > 0 {
			b.WriteString(renderRunning(m.spinner.View(), "waiting for approval", ui.Invokr.Warn, m.sentAt, m.mainWidth()) + "\n\n")
		} else if !m.compactingAt.IsZero() {
			b.WriteString(renderRunning(m.spinner.View(), "compacting context", ui.Invokr.Info, m.compactingAt, m.mainWidth()) + "\n\n")
		} else if m.chatLog.toolRunning() {
			b.WriteString(renderRunning(m.spinner.View(), "running a tool", ui.Invokr.Info, m.sentAt, m.mainWidth()) + "\n\n")
		} else {
			b.WriteString(renderThinking(m.spinner.View(), m.sentAt, m.heardAt, m.mainWidth()) + "\n\n")
		}
	}
	if m.approvalQueue != nil {
		if items := m.approvalQueue.Snapshot(); len(items) > 0 {
			m.approvals.Show(items)
			b.WriteString(m.approvalPanelView(items) + "\n")
			if m.approvals.tooEarly {
				b.WriteString("  " + ui.Invokr.Warn.Render(ansi.Truncate("that key came too early and did not count; wait a second, then press it once", max(1, m.mainWidth()-2), "…")) + "\n")
			} else if m.input.Value() != "" {
				b.WriteString("  " + ui.Invokr.Muted.Render("your text is kept and comes back after this answer") + "\n")
			}
			b.WriteString("\n")
		}
	}

	return b.String()
}

// compactHelpWidth leaves room for the input and chat panes on narrow terminals.
const compactHelpWidth = 100

func (m *model) submit() (*model, tea.Cmd) {
	if m.pendingApprovals() > 0 || m.logPanel.mode == modeLogs {
		return m, nil
	}

	// Enter accepts the highlighted suggestion, but only for slash commands:
	// `/h` + enter means "run /help". An `@file` suggestion is left alone —
	// enter there must send the message exactly as the user typed it.
	if m.completion.active() && strings.HasPrefix(m.completion.token, "/") {
		m.input.SetValue(strings.TrimSuffix(m.completion.selected(m.input.Value()), " "))
		m.input.CursorEnd()
	}
	// The universal multiline fallback: a line ending in a backslash continues
	// on the next one, for terminals that deliver none of the newline chords.
	if strings.HasSuffix(m.input.Value(), "\\") {
		m.input.SetValue(strings.TrimSuffix(m.input.Value(), "\\") + "\n")
		m.input.MoveToEnd()
		return m, nil
	}
	m.completion.dismiss()
	text := strings.TrimSpace(m.input.Value())
	if cmd, handled := m.runCommand(text); handled {
		return m, cmd
	}
	m.input.Reset()
	m.browsing, m.historyPos, m.draft = false, -1, ""
	// Enter hands the input back whether the message queues or sends: a stale
	// line keeps an open approval's decision keys off and glues the next typed
	// slash command onto the old prompt.
	if text == "" {
		return m, nil
	}
	if m.busy() {
		return m, m.queueWhileBusy(text)
	}

	if text == "exit" || text == "quit" {
		return m, m.quitCmd()
	}
	// "/help" (with slash) is already handled by runCommand above; only the
	// bare "help" alias (no slash, so runCommand never sees it) lands here.
	if text == "help" {
		return m.showHelp()
	}

	return m, m.sendPrompt(text)
}

func (m *model) busy() bool { return m.sending || m.compacting }

// Only a turn in flight can take a mid-turn steer; a compaction just holds the queue.
func (m *model) queueWhileBusy(text string) tea.Cmd {
	m.queued = append(m.queued, text)
	m.appendHistory(text)
	// Only text can join a running turn: a prompt with an image, and those
	// behind it, wait for the turn to end.
	if m.sending && !m.imageQueued() {
		m.steer(text)
	}
	return nil
}

// sendPrompt starts the turn for text the caller has already accepted. submit
// owns the input it clears; the queue flush does not, so a draft the user
// pulled back with up-arrow survives the sends that follow.
func (m *model) sendPrompt(text string) tea.Cmd {
	m.appendHistory(text)
	m.lastPrompt, m.steeredTurn = text, nil
	m.recorded, m.recordedWarning, m.turnStart = nil, "", m.chatLog.nextID
	m.chatLog.recordedTools = nil
	m.chatLog.Append(message{role: "user", text: text})
	m.sending = true
	m.sentAt = time.Now()
	m.heardAt = m.sentAt
	m.userScrolled = false
	m.syncChatViewport(true)

	sendCtx, cancel := context.WithCancel(m.ctx)
	m.cancelSend = cancel
	images := m.takeImages(text)
	return tea.Batch(func() tea.Msg {
		resp, err := m.send(sendCtx, text, images)
		return responseMsg{text: resp.Message, usage: resp.Usage, failures: resp.ToolFailures, evidence: resp.ExecutionEvidence, err: err}
	}, m.persistHistoryCmd(text), m.spinner.Tick)
}

// flushQueued sends one queued message when a turn ends clean, oldest first, so
// a burst typed while the model worked goes out one turn at a time and each
// response can react to the message before it. The rest stay queued, and the
// flush chains through the turn this send ends. A stopped or failed turn leaves
// the queue alone: those messages wait for the next Enter, so an interrupt
// cannot spend a message the user did not re-confirm. An esc during a compaction
// is that confirmation: the queue line says it sends.
func (m *model) flushQueued(turnInterrupted bool, err error) tea.Cmd {
	confirmed := m.sendOnStop
	m.sendOnStop = false
	if (turnInterrupted || err != nil) && !confirmed || len(m.queued) == 0 {
		return nil
	}
	text := m.queued[0]
	m.queued = m.queued[1:]
	return m.sendPrompt(text)
}

func (m *model) updateCompaction() (tea.Model, tea.Cmd) {
	m.drainToolEvents()
	last := m.chatLog.Last()
	failed := last != nil && strings.HasPrefix(last.text, summaryFailedNotice)
	cancelled := m.stopping
	if m.cancelSend != nil {
		m.cancelSend()
	}
	m.compacting, m.compactingAt, m.cancelSend, m.stopping = false, time.Time{}, nil, false
	usage, known := sessionUsage(m.session)
	switch {
	case cancelled:
		m.chatLog.Append(message{role: "tool", text: "⏹ compaction cancelled"})
	case failed && usage.LatestPromptTokens+usage.LatestCompletionTokens == m.usage.LatestPromptTokens+m.usage.LatestCompletionTokens:
		// The notice above says so.
	case known && usage.LatestPromptTokens != m.usage.LatestPromptTokens:
		m.usage = usage
		m.chatLog.Append(message{role: "tool", text: "context after compaction, estimated: " + strings.TrimPrefix(contextUsageLine(usage), "context: ")})
	case known && usage.LatestPromptTokens > 0:
		m.chatLog.Append(message{role: "tool", text: "nothing old enough to compact"})
	}
	return m, m.flushQueued(cancelled, nil)
}

type contextCompactor interface{ RequestCompaction() }

func requestContextCompaction(session turn.Session) {
	if compactor, ok := session.(contextCompactor); ok {
		compactor.RequestCompaction()
	}
}

// modelName is the model cell: the model the backend reported serving when it
// reports one, otherwise the configured name. A router profile's pin can serve a
// model the configured name never mentions, and showing that name tells the user
// nothing about what answered.
func (m *model) modelName() string {
	if rep, ok := m.session.(servedModelReporter); ok {
		if served := strings.TrimSpace(rep.ServedModel()); served != "" {
			return served
		}
	}
	return currentModel(m.session)
}

// servedModelReporter is the narrow capability interface onto a session that
// reports the model its provider echoed on the last response.
type servedModelReporter interface {
	ServedModel() string
}

func currentModel(session turn.Session) string {
	if sw, ok := session.(modelSwitcher); ok {
		return sw.Model()
	}
	return ""
}

type modelSwitcher interface {
	SetModel(string)
	Model() string
}

type modelLister interface {
	ListModels(context.Context) ([]string, error)
}

func switchModelOnSession(session turn.Session, name string) {
	if sw, ok := session.(modelSwitcher); ok {
		sw.SetModel(name)
		share.Changed()
	}
}

type modelListMsg struct {
	models  []string
	current string
	err     error
}

func fetchModelList(ctx context.Context, session turn.Session) modelListMsg {
	current := currentModel(session)
	lister, ok := session.(modelLister)
	if !ok {
		return modelListMsg{current: current}
	}
	models, err := lister.ListModels(ctx)
	return modelListMsg{models: models, current: current, err: err}
}

// runModelCommand is /model: a name switches the session's model, a bare
// command fetches the provider's list for the picker.
func runModelCommand(m *model, text string, _ []string) tea.Cmd {
	parts := strings.SplitN(text, " ", 2)
	if len(parts) < 2 {
		ctx, sess := m.ctx, m.session
		return func() tea.Msg { return fetchModelList(ctx, sess) }
	}
	name := strings.TrimSpace(parts[1])
	feedback := "usage: /model <name>"
	switch {
	case name == "":
	case m.sending:
		switchModelOnSession(m.session, name)
		feedback = "model switch to " + name + " queued — applies next turn"
	default:
		switchModelOnSession(m.session, name)
		feedback = "model set to " + name + " (applies from next turn)"
	}
	m.chatLog.Append(message{role: "tool", text: feedback})
	m.syncChatViewport(true)
	return nil
}

func (m *model) handleModelListMsg(msg modelListMsg) (*model, tea.Cmd) {
	if m.settings.open {
		m.settings.models = msg.models
		return m, m.buildSettingsTab(1)
	}
	switch {
	case msg.err != nil:
		m.commandMessage("error fetching models: " + msg.err.Error())
	case len(msg.models) == 0:
		// Nothing to pick from, so fall back to reporting what is in use.
		text := "(provider returned no model list)"
		if msg.current != "" {
			text = "current: " + msg.current + "\n" + text
		}
		m.commandMessage(text)
	default:
		m.modelPicker.showModels(msg.models, msg.current)
	}
	m.syncChatViewport(true)
	return m, nil
}

func (m *model) updateChatViewportKey(msg tea.KeyPressMsg) bool {
	if m.logPanel.mode == modeLogs {
		return false
	}

	m.syncChatViewport(false)
	switch {
	case key.Matches(msg, m.keys.PageUp):
		m.chat.ScrollBy(-m.chatVisibleLines())
	case key.Matches(msg, m.keys.PageDn):
		m.chat.ScrollBy(m.chatVisibleLines())
	case key.Matches(msg, m.keys.ToggleHints):
		// Collapsing the hints frees a line at some widths, so the viewport is
		// resized below.
		m.setHideHints(!m.hideHints)
	case key.Matches(msg, m.keys.ScrollUp):
		m.chat.ScrollBy(-scrollStep)
	case key.Matches(msg, m.keys.ScrollDown):
		m.chat.ScrollBy(scrollStep)
	case key.Matches(msg, m.keys.Home):
		m.chat.ScrollToTop()
	case key.Matches(msg, m.keys.End):
		m.chat.ScrollToBottom()
	default:
		return false
	}
	// Once the user scrolls away from the bottom, stop auto-following new output
	// so spinner/log ticks can't yank the view back down; resume following only
	// when they return to the bottom (End, or paging down to it).
	m.syncChatViewport(false)
	m.userScrolled = !m.chat.Following()
	return true
}

// scrollStep is how many lines one wheel notch or shift+arrow moves the chat.
const scrollStep = 3

func (m *model) updateMouseWheel(msg tea.MouseWheelMsg) (tea.Model, tea.Cmd) {
	if m.overlay.Update(msg) {
		return m, nil
	}
	if m.logPanel.mode == modeLogs {
		m.syncLogViewport()
		switch msg.Button {
		case tea.MouseWheelUp:
			m.logPanel.viewport.ScrollUp(scrollStep)
		case tea.MouseWheelDown:
			m.logPanel.viewport.ScrollDown(scrollStep)
		}
		return m, nil
	}
	m.syncChatViewport(false)
	switch msg.Button {
	case tea.MouseWheelUp:
		m.chat.ScrollBy(-scrollStep)
	case tea.MouseWheelDown:
		m.chat.ScrollBy(scrollStep)
	default:
		return m, nil
	}
	m.userScrolled = !m.chat.Following()
	return m, nil
}

func (m *model) syncChatViewport(forceBottom bool) {
	m.chat.SetItems(m.transcriptItems())
	if forceBottom && !m.userScrolled {
		m.chat.ScrollToBottom()
	}
	m.chat.Render(m.mainWidth(), m.chatVisibleLines())
}

// followViewport re-lays a viewport out around new content and keeps it pinned
// to the bottom when it was already there — or when the caller insists, which
// is what makes new output follow while a scrolled-back reader stays put.
func followViewport(v *viewport.Model, width, height int, content string, forceBottom bool) {
	atBottom := v.AtBottom()
	v.SetWidth(width)
	v.SetHeight(height)
	v.SetContent(content)
	if forceBottom || atBottom || v.PastBottom() {
		v.GotoBottom()
	}
}

func (m *model) yoloFrame() bool { return m.policy.Mode() == approval.YOLO }

// frameInset is what the YOLO frame costs the layout: a column on each side
// (half of it is the one top row). A prompting session keeps the whole terminal.
func (m *model) frameInset() int {
	if m.yoloFrame() {
		return 2
	}
	return 0
}

func (m *model) chatVisibleLines() int {
	// An empty footer or popup occupies no row at all; the input and the status
	// row always occupy at least one.
	rows := func(text string) int { return strings.Count(text, "\n") + 1 }
	optional := func(text string) int {
		if text == "" {
			return 0
		}
		return rows(text)
	}
	chrome := lipgloss.Height(m.tabStrip()) + optional(m.modeBanner()) + optional(m.footer()) + optional(m.completion.view()) + max(1, rows(m.inputArea())) + rows(m.statusRow())
	return max(1, m.height-m.frameInset()/2-chrome)
}

func (m *model) showHelp() (*model, tea.Cmd) {
	// ShowAll outranks the ctrl+g preference (see helpHint), so asking for help
	// while the hints are hidden draws them for as long as the popup is up
	// without touching the stored preference: dismissing it hides them again.
	m.help.ShowAll = !m.help.ShowAll
	// The command table goes in the popup rather than the transcript, so it no
	// longer piles up a copy per press; esc takes it back down.
	m.overlay.Open("help", renderCommandHelp(m.overlayContentWidth()))
	m.syncChatViewport(true)
	return m, nil
}
