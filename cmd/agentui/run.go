package agentui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/invokr-agent/invokr/capability/approval"
	"github.com/invokr-agent/invokr/platform/events"
	"github.com/invokr-agent/invokr/platform/turn"
	"github.com/invokr-agent/invokr/support/fsutil"

	tea "charm.land/bubbletea/v2"
)

type LogSource interface {
	Lines() []string
}

// ErrNewSession asks the CLI owner to reopen the UI with a fresh session.
var ErrNewSession = errors.New("new session requested")

type Params struct {
	// ServerNotice is shown at the top of a fresh transcript when the model
	// server did not answer the start-up probe or does not list the model.
	ServerNotice string
	// Skips are the servers, tools, skills and agents start-up left out.
	Skips         *events.Skips
	Session       turn.Session
	Commands      CommandBackend
	EventBus      events.Bus
	Approvals     *approval.Broker
	Grants        *approval.Store
	Logs          LogSource
	LogView       bool
	PromptHistory turn.PromptHistory
	// PrefsDir is where the TUI keeps its view preferences. Empty disables
	// persistence, which is what the plain and test paths want.
	PrefsDir string
	// SyntaxTheme is config's ui.syntax_theme. Empty matches the terminal
	// background; a stylesheet picked in the settings View tab shadows it.
	SyntaxTheme string
	// NotifyMode is config's ui.notify. A mode picked in the settings View tab
	// shadows it.
	NotifyMode string
	Transcript []turn.TranscriptMessage
	// RecordInterrupted saves a prompt the user stopped and the part of the
	// answer shown so far, so a resumed session has both. Nil skips it (plain and test paths).
	RecordInterrupted func(sessionID, answer string, prompts ...string)
	In                io.Reader
	Out, ErrOut       io.Writer
}

func validateRunArgs(p Params) error {
	switch {
	case p.Session == nil:
		return fmt.Errorf("agent session is required")
	case p.In == nil:
		return fmt.Errorf("input is required")
	case p.Out == nil:
		return fmt.Errorf("output is required")
	case p.EventBus == nil:
		return fmt.Errorf("event bus is required")
	case p.PromptHistory == nil:
		return fmt.Errorf("prompt history is required")
	}
	return nil
}

func Run(ctx context.Context, p Params) error {
	if err := validateRunArgs(p); err != nil {
		return err
	}

	defer p.Skips.Attach(nil)
	if !fsutil.IsTerminal(p.In) {
		return runPlainWithCommands(ctx, p.Session, p.Commands, p.Approvals, p.Grants, p.EventBus, p.In, p.Out, p.ErrOut, p.Skips)
	}

	toolEvents := newToolEventQueue()
	initialHistory := loadHistory(ctx, p.PromptHistory)
	var approvalQueue *approval.ApprovalQueue
	if p.Approvals != nil {
		approvalQueue = approval.NewApprovalQueue(ctx, p.Approvals)
		approvalQueue.SetStandingGrants(p.Grants)
		setContinueGate(p.Session, panelGate(p.Approvals))
	}
	uiModel := newModelWithCommands(ctx, p.Session, p.Commands, toolEvents, approvalQueue, p.Logs, p.LogView, p.PromptHistory, initialHistory)
	for _, item := range p.Transcript {
		uiModel.appendSavedTranscript(item)
	}
	if slices.ContainsFunc(p.Transcript, func(item turn.TranscriptMessage) bool { return item.Role == "user" }) {
		uiModel.resumed = true
		// A session's mode is not saved, so a resume says which one it runs in.
		uiModel.chatLog.Append(message{role: "tool", text: "resumed in " + string(uiModel.policy.Mode()) + " mode (the earlier mode is not saved; shift+tab changes it)"})
	}
	if p.ServerNotice != "" {
		uiModel.chatLog.Append(message{role: "error", text: p.ServerNotice})
	}
	uiModel.recordInterrupted = p.RecordInterrupted
	uiModel.grants = p.Grants
	uiModel.prefsPath = prefsPath(p.PrefsDir)
	saved := loadPrefs(uiModel.prefsPath)
	uiModel.hideHints = saved.HideHints
	uiModel.mouseMode, _ = parseMouseMode(saved.MouseMode)
	uiModel.notify.mode, _ = parseNotifyMode(cmp.Or(saved.NotifyMode, p.NotifyMode))
	setSyntaxTheme(cmp.Or(saved.SyntaxTheme, p.SyntaxTheme))
	defer func() {
		// The quit path has no TUI left to hand the restart to, so run it here;
		// restartRelay is bounded, so a hung agent-relay cannot hold shutdown.
		if _, restart := closeShare(); restart != nil {
			restart()
		}
		if approvalQueue != nil {
			approvalQueue.Close()
		}
	}()
	program := tea.NewProgram(uiModel, tea.WithContext(ctx), tea.WithInput(p.In), tea.WithOutput(p.Out))
	// The share reports through the program: its watcher and its restart command
	// run off the event loop, so only Update touches the model.
	setShareHost(p.Session, p.Approvals, approvalQueue, p.EventBus, ctx,
		func(text string) { program.Send(shareNoteMsg{text}) })
	go watchRelay(ctx, func() { program.Send(relayChangedMsg{}) })
	unregister := registerToolEvents(p.EventBus, p.Session, toolEvents.Push, func() {
		program.Send(toolEventsReadyMsg{})
	})
	defer unregister()
	go p.Skips.Attach(noticeTo(ctx, p.EventBus, p.Session)) // waits for the program to run
	finalModel, err := program.Run()
	if err != nil {
		return err
	}
	if got, ok := finalModel.(*model); ok && got.err != nil {
		return got.err
	}
	return nil
}

// noticeTo shows a text as a notice of session.
func noticeTo(ctx context.Context, bus events.Bus, session turn.Session) func(string) {
	sessionID := ""
	if identified, ok := session.(turn.IdentifiedSession); ok {
		sessionID = identified.SessionID()
	}
	return func(text string) { events.Notice(ctx, bus, sessionID, "", text) }
}

// A session without the hook (ACP, exec, jobs) keeps the best-effort wrap-up.
func setContinueGate(session turn.Session, gate turn.ContinueGate) {
	if asker, ok := session.(interface{ SetContinueGate(turn.ContinueGate) }); ok {
		asker.SetContinueGate(gate)
	}
}

// PolicyChecked stops a standing grant from answering the continue prompt, and
// an empty Subject leaves "a" no pattern to store: each grant is one batch.
func panelGate(approvals *approval.Broker) turn.ContinueGate {
	return func(ctx context.Context, reason string) bool {
		decision, err := approvals.RequestApproval(ctx, approval.Request{Tool: "continue", Summary: reason, PolicyChecked: true})
		return err == nil && decision.Approved
	}
}
