package ui

import (
	"fmt"
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/antonikliment/tuikit"
)

// Theme is the app's rendering palette: a tuikit.Theme every tuikit component
// draws from, plus the lipgloss styles the hand-rolled renderers use. The two
// are always derived from the same colors — Palette is the source, the styles
// are views onto it.
type Theme struct {
	Palette tuikit.Theme

	Frame   lipgloss.Style // panel borders, dividers, the prompt marker
	Accent  lipgloss.Style // brand, user turns, selection
	Danger  lipgloss.Style // failures, denials
	Muted   lipgloss.Style // metadata, hints
	Text    lipgloss.Style // assistant body copy
	Success lipgloss.Style // completed tools
	Info    lipgloss.Style // commands, running state
	Warn    lipgloss.Style // section headers, approvals
	// Thinking is the model's reasoning and the narration it writes before a
	// tool call: dimmer than an answer and set behind a gutter, so it never
	// reads as a reply.
	Thinking lipgloss.Style
	// Notice is invokr talking, not the model: mode changes, approval
	// decisions, command feedback.
	Notice lipgloss.Style
	// YoloFrame rules the whole UI on all four edges, and only in a YOLO
	// session: a prompting session draws no border at all, so a framed screen
	// means "every call runs unprompted" and nothing else. It reuses the
	// palette's yellow — the colour the approval chrome already speaks — as a
	// role of its own so the frame can be themed apart from a warning line.
	YoloFrame lipgloss.Style

	// SelectedBg fills the cursor row in the pickers and completion popup —
	// the one place the design paints a background, because a foreground
	// change alone does not read as "this row is the selection".
	SelectedBg color.Color
	// ChipBg fills inline code chips (a shell command, a filename).
	ChipBg color.Color
	// DiffAddBg and DiffDelBg tint added and removed lines across the full
	// width of an edit diff, under the syntax colors.
	DiffAddBg, DiffDelBg color.Color

	Gradient []color.Color

	// Background paints the whole screen and Foreground is the unstyled text on
	// it. Nil leaves the terminal's own.
	Background, Foreground color.Color
	Dark                   bool
	// Syntax is the chroma stylesheet that suits the theme.
	Syntax string
}

// Invokr is the live theme. It is rebuilt once when the terminal reports its
// background color (see cmd/agentui: tea.RequestBackgroundColor), then read
// from the single-threaded Bubble Tea loop.
//
// ponytail: a reassigned global rather than a value threaded through every
// render function — 60-odd call sites, one writer, one goroutine.
var Invokr = NewTheme(true)

// NewTheme is the default look for a dark or light terminal. Output that scrolls
// with the shell always uses it: a line there cannot paint the ground it sits on.
func NewTheme(isDark bool) Theme {
	t, _ := LoadTheme("", DefaultTheme, nil, isDark)
	return t
}

// newTheme maps the colors of a theme file onto the styles.
func newTheme(colors map[string]string) Theme {
	c := func(role string) color.Color { return lipgloss.Color(colors[role]) }
	palette := tuikit.Theme{
		Brand: c("brand"), Blue: c("accent"), Yellow: c("warn"), Green: c("ok"), Red: c("error"),
		Cyan: c("notice"), Muted: c("muted"), FocusBorder: c("border"),
	}

	return Theme{
		Palette:  palette,
		Frame:    fg(palette.FocusBorder),
		Accent:   fg(palette.Brand).Bold(true),
		Danger:   fg(palette.Red).Bold(true),
		Muted:    fg(palette.Muted),
		Text:     fg(c("text")),
		Success:  fg(palette.Green),
		Info:     fg(palette.Blue),
		Warn:     fg(palette.Yellow),
		Thinking: fg(c("thinking")).Italic(true),
		Notice:   fg(palette.Cyan),

		// The frame is the approval yellow, not a colour of its own: the border
		// and the warning row are the same subject, so they are the same hue.
		YoloFrame: fg(palette.Yellow),

		SelectedBg: c("selection"),
		ChipBg:     c("chip"),
		DiffAddBg:  c("diff_add"),
		DiffDelBg:  c("diff_del"),
		Gradient:   []color.Color{c("gradient_1"), c("gradient_2"), c("gradient_3"), c("gradient_4")},
	}
}

func fg(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }

// Hex renders a palette color as "#rrggbb", for libraries that take colors as
// strings rather than as color.Color — glamour's ansi.StyleConfig is the one
// that matters here.
func Hex(c color.Color) string {
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("#%02x%02x%02x", r>>8, g>>8, b>>8)
}

// Pill renders a short label on a filled background in the given style — the
// env and model badges on the banner, an approval's tier tag.
func (t Theme) Pill(style lipgloss.Style, s string) string {
	return style.Background(t.ChipBg).Render(" " + s + " ")
}

func (t Theme) Chip(s string) string { return t.Pill(t.Text, s) }

func (t Theme) GradientText(s string) string {
	runes := []rune(s)
	if len(runes) == 0 || len(t.Gradient) == 0 {
		return t.Accent.Render(s)
	}

	var b strings.Builder
	for i, r := range runes {
		color := t.Gradient[(i*len(t.Gradient))/len(runes)]
		b.WriteString(lipgloss.NewStyle().Foreground(color).Bold(true).Render(string(r)))
	}
	return b.String()
}
