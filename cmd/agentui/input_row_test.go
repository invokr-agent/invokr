package agentui

import (
	"context"
	"strings"
	"testing"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// TestCursorDisplayRowCountsWrappedAndEarlierLines: the caret row is the
// wrapped rows above the cursor in its own line plus every row of the lines
// before it.
func TestCursorDisplayRowCountsWrappedAndEarlierLines(t *testing.T) {
	ta := textarea.New()
	ta.SetWidth(20)
	ta.SetHeight(20)
	ta.SetValue("short\n" + strings.Repeat("word ", 12))
	want := 1 + ta.LineInfo().RowOffset
	if want < 2 {
		t.Fatalf("setup: second line should wrap, RowOffset = %d", ta.LineInfo().RowOffset)
	}
	if got := cursorDisplayRow(ta); got != want {
		t.Fatalf("cursorDisplayRow = %d, want %d", got, want)
	}
	ta.SetValue("one line")
	if got := cursorDisplayRow(ta); got != 0 {
		t.Fatalf("single-row draft: cursorDisplayRow = %d, want 0", got)
	}
}

// TestInputAreaRedrawsAfterTypingAndThemeChange: the memoised box follows the
// draft and a theme change.
func TestInputAreaRedrawsAfterTypingAndThemeChange(t *testing.T) {
	m := newModel(context.Background(), &fakeSession{}, nil, nil, nil, false, nil, nil)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	before := m.inputArea()
	m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	if after := m.inputArea(); after == before || !strings.Contains(after, "x") {
		t.Fatalf("box did not follow the draft: %q", after)
	}
	m.inputView = "stale"
	m.applyTheme()
	if m.inputArea() == "stale" {
		t.Fatal("box was not redrawn after a theme change")
	}
}

func TestLongPasteArrivesWholeOrNotAtAll(t *testing.T) {
	m := newModel(context.Background(), &fakeSession{}, nil, nil, nil, false, nil, nil)
	m.Update(tea.PasteMsg{Content: strings.Repeat("a log line\r\n", maxDraftLines)})
	if got := m.input.Value(); got != "" || !strings.Contains(m.chatContent(), "would have 2001 lines") {
		t.Fatalf("draft of %d bytes, chat: %q", len(got), m.chatContent())
	}
	m.Update(tea.PasteMsg{Content: strings.Repeat("a log line\n", 500) + "last line"})
	if got := m.input.Value(); m.input.LineCount() != 501 || !strings.HasSuffix(got, "\nlast line") {
		t.Fatalf("%d of 501 lines arrived", m.input.LineCount())
	}
	m.Update(tea.PasteMsg{Content: strings.Repeat("a log line\n", 1500)}) // too long only with the draft
	if m.input.LineCount() != 501 || !strings.Contains(m.chatContent(), "would have 2001 lines and 22009 characters") {
		t.Fatalf("draft of %d lines, chat: %q", m.input.LineCount(), m.chatContent())
	}
	m.input.Reset()
	m.Update(tea.PasteMsg{Content: strings.Repeat("x", maxDraftChars+1)})
	if m.input.Length() != 0 || !strings.Contains(m.chatContent(), "1 lines and 100001 characters") {
		t.Fatalf("one long line: draft of %d characters, chat: %q", m.input.Length(), m.chatContent())
	}
}

// TestInputBoxKeepsTheTextareaRows: the box must not wrap the textarea's rows
// a second time.
func TestInputBoxKeepsTheTextareaRows(t *testing.T) {
	report := "total for data/stock.csv is off: I get 395.26, it prints 391.39. I think it's ParsePrice, can you fix it?"
	for _, width := range []int{100, 40, 22} {
		for _, draft := range []string{report, report + "\n\n" + report, strings.Repeat("x", 250), strings.Repeat("日本語 ", 40), strings.Repeat("日", 90)} {
			m := newModel(context.Background(), &fakeSession{}, nil, nil, nil, false, nil, nil)
			m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
			check := func() {
				t.Helper()
				ta := m.input
				ta.SetVirtualCursor(false)
				inner := inputBox(m.mainWidth()).GetWidth() - 4
				if x := ta.Cursor().X; x >= inner {
					t.Fatalf("width %d: cursor in column %d of %d", width, x, inner)
				}
				rows := strings.Split(ansi.Strip(m.input.View()), "\n")
				box := strings.Split(ansi.Strip(m.inputArea()), "\n")
				if len(box) != len(rows)+2 {
					t.Fatalf("width %d: %d textarea rows became:\n%s", width, len(rows), strings.Join(box, "\n"))
				}
				for i, row := range rows {
					if got := strings.TrimRight(strings.Trim(box[i+1], "│"), " "); got != strings.TrimRight(" "+row, " ") {
						t.Fatalf("width %d row %d: %q, want %q", width, i, got, row)
					}
				}
			}
			m.Update(tea.PasteMsg{Content: draft})
			check()
			m.input.Reset()
			for _, r := range draft {
				m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
				check()
			}
		}
	}
}
