package agentui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/invokr-agent/invokr/platform/events"
	"github.com/invokr-agent/invokr/tools/system/shell"
)

func TestProcessListShowsStateAndLogTail(t *testing.T) {
	list := processList([]shell.BackgroundProcess{{Command: "go test ./...", StartedAt: time.Now()}, {Command: "false", Done: true, ExitCode: 1}})
	if !strings.Contains(list, "1  go test ./... · running") || !strings.Contains(list, "2  false · exit code 1") {
		t.Fatalf("list = %q", list)
	}
	log := filepath.Join(t.TempDir(), "p.log")
	if err := os.WriteFile(log, []byte(strings.Repeat("old\n", maxCodeBytes)+"last\x1b[2J line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if tail := processLog(log); !strings.HasSuffix(tail, "last line") || strings.Count(tail, "\n") != psLogLines {
		t.Fatalf("log tail = %q", tail)
	}
}

func TestBackgroundStartIsNotShownAsJSON(t *testing.T) {
	if got := shellText(`{"process_id":"202b","log_path":"/tmp/x.log"}`); got != "started in the background (/ps)" {
		t.Fatalf("row = %q", got)
	}
}

func TestNoticeDoesNotSplitAStreamingReply(t *testing.T) {
	var c chatLog
	for _, ev := range []events.Event{
		{Type: events.EventAssistantDelta, Delta: &events.AssistantDeltaPayload{Text: "one "}},
		{Type: events.EventNotice, Notice: &events.NoticePayload{Text: "background command finished"}},
		{Type: events.EventAssistantDelta, Delta: &events.AssistantDeltaPayload{Text: "two"}},
	} {
		c.ApplyEvent(ev)
	}
	if c.Len() != 2 || c.Last().text != "one two" {
		t.Fatalf("transcript = %+v", c.messages)
	}
}
