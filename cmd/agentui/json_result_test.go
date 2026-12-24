package agentui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestJSONResultsAreSummarisedAndReadable(t *testing.T) {
	row := func(tool, output string, expanded bool) string {
		return ansi.Strip(renderSettledBlock(message{role: "tool", toolName: tool, toolStatus: toolDone, toolOutput: output, expanded: expanded}, 40))
	}
	found := `{"results":[{"path":"a.go","line_start":1,"snippet":"x := 1\ny := 2"},{"path":"a.go","line_start":9,"snippet":"` + strings.Repeat("word ", 20) + `end"},{"path":"b.go","line_start":2,"snippet":"z"}]}`
	for _, tc := range []struct{ tool, output, want string }{
		{"file_search", found, "3 matches in 2 files"},
		{"file_search", `{"results":[]}`, "no matches"},
		{"process", `{"processes":[{"id":"p1"}]}`, "processes: 1"},
		{"read", `{"results":[]}`, "1 more line"},
		{"custom", "plain text", "1 more line"},
	} {
		if got := row(tc.tool, tc.output, false); !strings.Contains(got, tc.want) {
			t.Errorf("%s: row %q does not say %q", tc.tool, got, tc.want)
		}
	}
	detail := row("file_search", found, true)
	if strings.Contains(detail, `\n`) || !strings.Contains(detail, "path: b.go") || !strings.Contains(detail, "end") {
		t.Fatalf("the opened result is not readable:\n%s", detail)
	}
}
