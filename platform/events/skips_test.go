package events

import (
	"errors"
	"slices"
	"testing"
)

func TestSkipsWaitForAScreenAndAreToldOnce(t *testing.T) {
	var skips Skips
	var shown []string
	show := func(text string) { shown = append(shown, text) }
	skips.Report(`skill "a"`, errors.New("no description\nline two\x1b[2J"))
	skips.Attach(show)
	skips.Report(`skill "b"`, errors.New("late"))
	skips.Attach(nil) // a second session
	skips.Report(`skill "a"`, errors.New("no description\nline two\x1b[2J"))
	skips.Attach(show)
	if len(shown) != 2 || shown[1] != `skipped skill "b": late` {
		t.Fatalf("shown = %q", shown)
	}
	if slices.ContainsFunc([]rune(shown[0]), func(r rune) bool { return r < ' ' }) {
		t.Fatalf("control codes reach the screen: %q", shown[0])
	}
	var none *Skips
	none.Report("x", errors.New("y"))
	none.Attach(show)
}
