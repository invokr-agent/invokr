package ui

import (
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

func TestDefaultThemeKeepsItsColors(t *testing.T) {
	for dark, want := range map[bool]string{
		true:  "#4d7ae3 #8b5ee5 #e8c15a #6ec28a #e06a6a #6ec8d8 #5d6577 #232838 #c9cfdd #4a5266 #1c1830 #161b27 #16301f #3a1a1e #b98cff #a396ff #8d9cff #7aa2ff",
		false: "#5b86ea #9a72ea #9a6b00 #2f7d4f #c0392b #0f7285 #6b7280 #c7ccd9 #1f2430 #8089a0 #ece6fb #eceef4 #e3f4e8 #fbe6e6 #6d3fd4 #5a4bd2 #4655d1 #2f5fd0",
	} {
		th := NewTheme(dark)
		p := th.Palette
		var got []string
		for _, c := range append([]color.Color{p.Brand, p.Blue, p.Yellow, p.Green, p.Red, p.Cyan, p.Muted, p.FocusBorder, th.Text.GetForeground(), th.Thinking.GetForeground(), th.SelectedBg, th.ChipBg, th.DiffAddBg, th.DiffDelBg}, th.Gradient...) {
			got = append(got, Hex(c))
		}
		if strings.Join(got, " ") != want || th.Background != nil || th.Foreground != nil || th.Dark != dark {
			t.Fatalf("dark %v: background %v, colors\n%s\n%s", dark, th.Background, strings.Join(got, " "), want)
		}
	}
}

func contrast(a, b color.Color) float64 {
	lum := func(c color.Color) float64 {
		var sum float64
		r, g, bl, _ := c.RGBA()
		for i, v := range []uint32{r, g, bl} {
			x := float64(v) / 0xffff
			if x <= 0.04045 {
				x /= 12.92
			} else {
				x = math.Pow((x+0.055)/1.055, 2.4)
			}
			sum += x * []float64{0.2126, 0.7152, 0.0722}[i]
		}
		return sum
	}
	x, y := lum(a), lum(b)
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}

// Every text color of a shipped theme reads on everything it can sit on.
func TestPresetContrast(t *testing.T) {
	for _, name := range ThemeNames(t.TempDir()) {
		if name == DefaultTheme {
			continue
		}
		th, err := LoadTheme("", name, nil, true)
		if err != nil {
			t.Fatal(err)
		}
		file, _ := readTheme("", name)
		for _, role := range strings.Fields("text thinking muted brand accent ok warn error notice") {
			for _, bg := range []color.Color{th.Background, th.ChipBg, th.SelectedBg, th.DiffAddBg, th.DiffDelBg} {
				if got := contrast(lipgloss.Color(file.Colors[role]), bg); got < 4.5 {
					t.Errorf("%s: %s on %s is %.2f", name, role, Hex(bg), got)
				}
			}
		}
		for _, c := range append([]color.Color{th.Palette.FocusBorder}, th.Gradient...) {
			if got := contrast(c, th.Background); got < 3 {
				t.Errorf("%s: border or logo %s is %.2f", name, Hex(c), got)
			}
		}
	}
}

func TestLoadThemeRefusesBadFiles(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"typo":      `{"colours":{}}`,
		"badvalue":  `{"colors":{"brand":"red\u001b[31m"}}`,
		"badname":   `{"light":{"bra\u001bnd":"#ff0000"}}`,
		"truncated": `{"colors":`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name+".json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, want := range map[string]string{
		"typo": `unknown field "colours"`, "badvalue": `color brand: "red\x1b[31m" is not like #1e1e2e`,
		"badname": `unknown color name "bra\x1bnd"`, "truncated": "unexpected EOF", "nope": "does not exist", "../x": "does not exist",
	} {
		got, err := LoadTheme(dir, name, nil, true)
		if err == nil || !strings.Contains(err.Error(), want) || Hex(got.Palette.Brand) != "#4d7ae3" {
			t.Errorf("%s: err %v, brand %s", name, err, Hex(got.Palette.Brand))
		}
	}
}

func TestLoadThemeLayers(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "mine.json"), []byte(`{"colors":{"brand":"#112233"},"light":{"brand":"#445566"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	mine, err := LoadTheme(dir, "mine", nil, false)
	if err != nil || Hex(mine.Palette.Brand) != "#445566" || Hex(mine.Text.GetForeground()) != "#1f2430" {
		t.Fatalf("own theme on a light terminal: %v %s", err, Hex(mine.Palette.Brand))
	}
	over := map[string]string{"background": "#000000"}
	black, err := LoadTheme("", DefaultTheme, over, false)
	if err != nil || !black.Dark || Hex(black.Background) != "#000000" || Hex(black.Foreground) != "#c9cfdd" {
		t.Fatalf("black on a light terminal: %v dark %v", err, black.Dark)
	}
	t.Setenv("NO_COLOR", "1")
	if plain, _ := LoadTheme("", DefaultTheme, over, false); plain.Background != nil {
		t.Fatal("NO_COLOR paints a background")
	}
}
