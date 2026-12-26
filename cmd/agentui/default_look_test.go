package agentui

import (
	"image/color"
	"math"
	"regexp"
	"strconv"
	"testing"

	"github.com/antonikliment/tuikit"
	"github.com/charmbracelet/x/ansi"
	"github.com/invokr-agent/invokr/surface/ui"
)

// The default look keeps huh's form and chroma's code colors; on either ground
// the theme list and a comment in a diff must stay readable.
func TestDefaultLookReadsOnBothGrounds(t *testing.T) {
	previous := ui.Invokr
	t.Cleanup(func() { ui.Invokr = previous })
	luminance := func(c color.Color) float64 {
		linear := func(v uint32) float64 { return math.Pow(float64(v)/0xffff, 2.2) }
		r, g, b, _ := c.RGBA()
		return 0.2126*linear(r) + 0.7152*linear(g) + 0.0722*linear(b)
	}
	contrast := func(a, b color.Color) float64 {
		x, y := luminance(a), luminance(b)
		return (max(x, y) + 0.05) / (min(x, y) + 0.05)
	}
	for _, dark := range []bool{true, false} {
		ui.Invokr = ui.NewTheme(dark)
		ground := map[bool]color.Color{true: color.Black, false: color.White}[dark]
		if got := contrast(settingsStyles(false).Focused.UnselectedOption.GetForeground(), ground); got < 4.5 {
			t.Errorf("dark %v: theme list has contrast %.2f", dark, got)
		}
		line := tuikit.ChromaHighlighter(chromaTheme())("a.go", "// a comment")
		index := regexp.MustCompile(`38;5;(\d+)m`).FindStringSubmatch(line)
		if index == nil {
			t.Fatalf("no color in %q", line)
		}
		n, _ := strconv.Atoi(index[1])
		for _, bg := range []color.Color{ui.Invokr.DiffAddBg, ui.Invokr.DiffDelBg} {
			if got := contrast(ansi.IndexedColor(n), bg); got < 3 {
				t.Errorf("dark %v: comment in a diff has contrast %.2f", dark, got)
			}
		}
	}
}
