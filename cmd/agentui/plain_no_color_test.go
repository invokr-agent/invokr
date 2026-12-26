package agentui

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/invokr-agent/invokr/platform/events"
	"github.com/invokr-agent/invokr/platform/turn"
)

// markdownSession answers with Markdown, so the loop's own rendering is what the
// test reads back.
type markdownSession struct{ answer string }

func (s *markdownSession) Send(context.Context, string) (turn.AgentResponse, error) {
	return turn.AgentResponse{Message: s.answer}, nil
}

// escapingSession streams an answer whose colour codes arrive cut across the
// deltas, the way a provider's chunks cut them.
type escapingSession struct{ bus events.Bus }

func (s *escapingSession) Send(ctx context.Context, _ string) (turn.AgentResponse, error) {
	for _, piece := range []string{"plain \x1b[3", "1mred\x1b[0m end"} {
		s.bus.Dispatch(ctx, events.Event{Type: events.EventAssistantDelta, Delta: &events.AssistantDeltaPayload{Text: piece}})
	}
	return turn.AgentResponse{Message: "plain \x1b[31mred\x1b[0m end"}, nil
}

func plainLoop(t *testing.T, newSession func(events.Bus) turn.Session, input string) (stdout, stderr string) {
	t.Helper()
	bus := events.NewOrderedDispatcher(nil)
	var out, errOut bytes.Buffer
	if err := runPlain(context.Background(), newSession(bus), bus, strings.NewReader(input), &out, &errOut); err != nil {
		t.Fatalf("runPlain error = %v", err)
	}
	return out.String(), errOut.String()
}

func assertNoEscapeCodes(t *testing.T, stdout, stderr string) {
	t.Helper()
	for name, got := range map[string]string{"stdout": stdout, "stderr": stderr} {
		if strings.ContainsRune(got, 0x1b) {
			t.Errorf("%s carries an escape code: %q", name, got)
		}
	}
}

// Plain mode has no terminal to paint for: nothing the loop writes — banner,
// prompt, answer, tool trace — may carry an escape character, and the words of
// the answer have to survive.
func TestPlainModeWritesNoEscapeCodes(t *testing.T) {
	answer := "Some **bold** and `inline` text:\n\n```go\nfunc main() {}\n```\n"
	stdout, stderr := plainLoop(t, func(events.Bus) turn.Session { return &markdownSession{answer: answer} }, "hi\nexit\n")
	assertNoEscapeCodes(t, stdout, stderr)
	for _, want := range []string{"bold", "inline", "func main() {"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout lost %q: %q", want, stdout)
		}
	}
}

func TestPlainModeStripsEscapeCodesFromAnAnswer(t *testing.T) {
	stdout, stderr := plainLoop(t, func(bus events.Bus) turn.Session { return &escapingSession{bus: bus} }, "hi\nexit\n")
	assertNoEscapeCodes(t, stdout, stderr)
	for _, want := range []string{"plain", "red", "end"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout lost %q: %q", want, stdout)
		}
	}
}

func TestPlainHelpListsCommandsWithoutEscapeCodes(t *testing.T) {
	stdout, stderr := plainLoop(t, func(events.Bus) turn.Session { return &markdownSession{answer: "unused"} }, "/help\nexit\n")
	assertNoEscapeCodes(t, stdout, stderr)
	for _, want := range []string{"/help", "/mode", "/model", "/usage", "/compact"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("help lacks %s: %q", want, stdout)
		}
	}
}
