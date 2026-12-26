package agentui

import (
	"cmp"
	"errors"
	"os"
	"path/filepath"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/surface/ui"
)

type themeState struct {
	config config.UIConfig
	// picked is the theme kept in the settings, shown the one on screen: they
	// differ during a preview.
	picked, shown string
	// dark is what the terminal reported, nil before it answers.
	dark *bool
	// few marks a terminal with 16 colors: they come out unreadable on a
	// painted background, which is always exact.
	few bool
	// said is the last problem the chat named: a preview meets it at every step.
	said string
}

var theme = themeState{shown: ui.DefaultTheme}

// SetTheme reads the choice before the first screen, the session picker included.
func SetTheme(prefsDir string, cfg config.UIConfig) {
	theme.config, theme.picked = cfg, loadPrefs(prefsPath(prefsDir)).Theme
	theme.few = colorprofile.Env(os.Environ()) == colorprofile.ANSI
}

func savedTheme() string { return cmp.Or(theme.picked, theme.config.Theme, ui.DefaultTheme) }

func themesDir() string { return filepath.Join(config.InvokrHomeDir(), "themes") }

// setTerminalGround skips an answer that is only the color we painted.
func setTerminalGround(msg tea.BackgroundColorMsg) {
	if ui.Invokr.Background == nil {
		theme.dark = new(msg.IsDark())
	}
}

// loadTheme makes name the live palette. The config's single colors belong to
// the theme the config names, so another one is shown as it was designed.
func loadTheme(name string) (err error) {
	if theme.dark == nil {
		// It would ignore a painted background too, and leave dark text on black.
		return errors.New("this terminal does not report its background color")
	}
	theme.shown = name
	var colors map[string]string
	if name == cmp.Or(theme.config.Theme, ui.DefaultTheme) {
		colors = theme.config.Colors
	}
	if theme.few && (name != ui.DefaultTheme || colors != nil) {
		ui.Invokr = ui.NewTheme(*theme.dark)
		return errors.New("themes need a terminal with 256 colors")
	}
	ui.Invokr, err = ui.LoadTheme(themesDir(), name, colors, *theme.dark)
	return err
}

func (m *model) showTheme(name string) {
	if err := loadTheme(name); err != nil && err.Error() != theme.said {
		theme.said = err.Error()
		m.commandMessage(theme.said + "; using the default look")
	}
	m.applyTheme()
	for _, form := range m.settings.forms {
		if form != nil {
			form.Update(nil) // huh draws on Update, so an open form redraws here
		}
	}
}

// endPreview saves the theme on screen, if enter was pressed on the theme list,
// or goes back to the saved one.
func (m *model) endPreview(keep bool) {
	switch {
	case theme.shown == savedTheme(), keep && m.settings.forms[0].GetFocusedField().GetKey() != themeField:
	case keep:
		theme.picked = theme.shown
		m.savePrefs()
	default:
		m.showTheme(savedTheme())
	}
}

// settingsStyles colors the settings form. The default look keeps huh's own.
func settingsStyles(bool) *huh.Styles {
	t := ui.Invokr
	if t.Background == nil {
		s := huh.ThemeCharm(t.Dark)
		for _, f := range []*huh.FieldStyles{&s.Focused, &s.Blurred} { // huh's own is as bright as the ground
			f.Option, f.UnselectedOption = t.Text, t.Text
		}
		return s
	}
	s := huh.ThemeBase(t.Dark)
	for _, f := range []*huh.FieldStyles{&s.Focused, &s.Blurred} {
		f.Title, f.NoteTitle, f.SelectedOption = t.Accent, t.Accent, t.Accent
		f.Description, f.TextInput.Placeholder = t.Muted, t.Muted
		f.FocusedButton = f.FocusedButton.Foreground(t.Background).Background(t.Palette.Brand)
		f.BlurredButton = f.BlurredButton.Foreground(t.Foreground).Background(t.ChipBg)
	}
	return s
}
