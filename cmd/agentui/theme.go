package agentui

import (
	"cmp"
	"errors"
	"os"
	"path/filepath"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/surface/ui"
)

type themeState struct {
	config config.UIConfig
	// picked is the theme kept in the settings.
	picked string
	// dark is what the terminal reported, nil before it answers.
	dark *bool
	// few marks a terminal with 16 colors: they come out unreadable on a
	// painted background, which is always exact.
	few bool
}

var theme themeState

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
	if err := loadTheme(name); err != nil {
		m.commandMessage(err.Error() + "; using the default look")
	}
	m.applyTheme()
}
