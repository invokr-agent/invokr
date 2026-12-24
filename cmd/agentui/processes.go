package agentui

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/invokr-agent/invokr/platform/turn"
	"github.com/invokr-agent/invokr/support/strutil"
	"github.com/invokr-agent/invokr/tools/system/shell"
)

const (
	psUsage    = "/ps [log|stop <n>]"
	psLogLines = 20
)

func (m *model) sessionID() string {
	if identified, ok := m.session.(turn.IdentifiedSession); ok {
		return identified.SessionID()
	}
	return ""
}

func (m *model) runningProcesses() int {
	running := 0
	for _, p := range shell.BackgroundProcesses(m.sessionID()) {
		if !p.Done {
			running++
		}
	}
	return running
}

func (m *model) processCommand(args []string) string {
	list := shell.BackgroundProcesses(m.sessionID())
	if len(args) == 0 {
		return processList(list)
	}
	if len(args) != 2 {
		return "usage: " + psUsage
	}
	n, err := strconv.Atoi(args[1])
	if err != nil || n < 1 || n > len(list) {
		return fmt.Sprintf("no background command %q; /ps lists them", args[1])
	}
	p := list[n-1]
	switch args[0] {
	case "stop":
		if p.Done {
			return "already ended: " + strutil.VisibleControls(p.Command)
		}
		shell.StopBackground(m.sessionID(), p.ID)
		return "stopping: " + strutil.VisibleControls(p.Command)
	case "log":
		return processLog(p.LogPath)
	}
	return "usage: " + psUsage
}

func processLog(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return "error: " + err.Error()
	}
	defer func() { _ = file.Close() }()
	if info, err := file.Stat(); err == nil && info.Size() > maxCodeBytes {
		_, _ = file.Seek(-maxCodeBytes, io.SeekEnd)
	}
	data, err := io.ReadAll(io.LimitReader(file, maxCodeBytes))
	if err != nil {
		return "error: " + err.Error()
	}
	tail, _ := tailLines(strutil.VisibleControls(ansi.Strip(string(data))), psLogLines)
	return path + "\n" + strings.Join(tail, "\n")
}

func processList(list []shell.BackgroundProcess) string {
	if len(list) == 0 {
		return "no background commands in this session"
	}
	lines := make([]string, 0, len(list)+1)
	for i, p := range list {
		state := "running " + formatDuration(time.Since(p.StartedAt))
		if p.Done {
			state = fmt.Sprintf("exit code %d", p.ExitCode)
		}
		lines = append(lines, fmt.Sprintf("%d  %s · %s", i+1, strutil.VisibleControls(p.Command), state))
	}
	return strings.Join(append(lines, "/ps log <n> shows the output, /ps stop <n> ends one"), "\n")
}
