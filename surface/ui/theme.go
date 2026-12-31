package ui

import (
	"bytes"
	"cmp"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// DefaultTheme follows the terminal's own background, light or dark. It also
// supplies every color another theme leaves out.
const DefaultTheme = "invokr"

//go:embed themes/*.json
var presets embed.FS

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// themeFile is one theme, shipped or the user's own: names and colors, nothing
// else. Light holds what differs on a light background.
type themeFile struct {
	Syntax string            `json:"syntax"`
	Colors map[string]string `json:"colors"`
	Light  map[string]string `json:"light"`
}

// ThemeNames lists the shipped themes and the user's own in dir.
func ThemeNames(dir string) []string {
	shipped, _ := fs.Glob(presets, "themes/*.json")
	own, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	names := append(shipped, own...)
	for i, file := range names {
		names[i] = strings.TrimSuffix(filepath.Base(file), ".json")
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// LoadTheme layers the default look, the named theme and single colors from the
// config. Any mistake returns the default look and says why.
func LoadTheme(dir, name string, over map[string]string, isDark bool) (Theme, error) {
	base, _ := readTheme("", DefaultTheme)
	own, err := readTheme(dir, name)
	for _, colors := range []map[string]string{own.Colors, own.Light, over} {
		err = cmp.Or(err, checkColors(colors, base.Colors))
	}
	if err != nil {
		own, over, err = base, nil, fmt.Errorf("theme %q: %w", name, err)
	}
	layer := func(isDark bool) map[string]string {
		colors := map[string]string{}
		for _, file := range []themeFile{base, own} {
			maps.Copy(colors, file.Colors)
			if !isDark {
				maps.Copy(colors, file.Light)
			}
		}
		maps.Copy(colors, over)
		return colors
	}
	colors := layer(isDark)
	// A painted background decides light or dark, whatever the terminal has.
	if bg := colors["background"]; bg != "" {
		isDark = tea.BackgroundColorMsg{Color: lipgloss.Color(bg)}.IsDark()
		colors = layer(isDark)
	}
	t := newTheme(colors)
	t.Syntax, t.Dark = own.Syntax, isDark
	if bg := colors["background"]; bg != "" && os.Getenv("NO_COLOR") == "" {
		t.Background, t.Foreground = lipgloss.Color(bg), lipgloss.Color(colors["text"])
	}
	return t, err
}

// readTheme prefers the user's file. Both file systems refuse a name that leaves
// their directory.
func readTheme(dir, name string) (t themeFile, err error) {
	data, err := fs.ReadFile(os.DirFS(dir), name+".json")
	if err != nil {
		data, err = presets.ReadFile("themes/" + name + ".json")
	}
	if err != nil {
		return t, fs.ErrNotExist
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	err = decoder.Decode(&t)
	return t, err
}

// checkColors takes the default theme's colors as the list of valid names.
func checkColors(colors, known map[string]string) error {
	for role, value := range colors {
		if known[role] == "" && role != "background" {
			return fmt.Errorf("unknown color name %q", role)
		}
		if !hexColor.MatchString(value) {
			return fmt.Errorf("color %s: %q is not like #1e1e2e", role, value)
		}
	}
	return nil
}
