package setup

import (
	"errors"
	"io"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
)

// pageForm returns the form the interactive questionnaire would run.
func pageForm(t *testing.T) *huh.Form {
	t.Helper()
	real := runForm
	t.Cleanup(func() { runForm = real })
	var form *huh.Form
	runForm = func(f *huh.Form, _ bool) error { form = f; return ErrCancelled }
	if _, err := runQuestionnairePage(strings.NewReader(""), io.Discard, Answers{}, "~/.invokr"); !errors.Is(err, ErrCancelled) {
		t.Fatalf("questionnaire returned %v", err)
	}
	form.Init()
	return form
}

func TestFirstScreenShowsHeaderAndQuestion(t *testing.T) {
	form := pageForm(t)
	form.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	view := form.View()
	if lines := strings.Count(view, "\n") + 1; lines > 24 {
		t.Fatalf("the first screen is %d lines tall, so its top scrolls away:\n%s", lines, view)
	}
	for _, want := range []string{"setup 1 of", "ctrl+c quit", "LLM provider base URL"} {
		if !strings.Contains(view, want) {
			t.Fatalf("first screen lacks %q:\n%s", want, view)
		}
	}
}

func TestFirstRunAsksTwoStepsUnlessMoreIsChosen(t *testing.T) {
	form := pageForm(t)
	form.NextGroup()
	if view := form.View(); !strings.Contains(view, "setup 2 of 2") || !strings.Contains(view, "More options?") {
		t.Fatalf("second step is not the offer of more options:\n%s", view)
	}
	form.NextGroup()
	if form.State != huh.StateCompleted {
		t.Fatalf("setup asks further questions without being told to:\n%s", form.View())
	}
}
