package agentui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/invokr-agent/invokr/capability/approval"
	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/platform/setup"
	"github.com/invokr-agent/invokr/support/fsutil"
)

func openSettingsModel(t *testing.T) *model {
	t.Helper()
	t.Setenv("INVOKR_HOME", t.TempDir())
	m := newTestModelWithHiddenLogs()
	m.width, m.height = 120, 40
	m.prefsPath = filepath.Join(t.TempDir(), prefsFile)
	m.Update(testModifiedKey('o', tea.ModCtrl))
	if !m.settings.open {
		t.Fatal("ctrl+o did not open the settings panel")
	}
	return m
}

func TestSettingsOpenCloseAndTabs(t *testing.T) {
	m := openSettingsModel(t)
	m.Update(testModifiedKey(tea.KeyRight, tea.ModCtrl))
	if m.settings.tab != 1 {
		t.Fatalf("ctrl+→ tab = %d, want 1", m.settings.tab)
	}
	m.Update(testModifiedKey(tea.KeyLeft, tea.ModCtrl))
	m.Update(testModifiedKey(tea.KeyLeft, tea.ModCtrl))
	if m.settings.tab != len(settingsTitles)-1 {
		t.Fatalf("ctrl+← wrap tab = %d, want %d", m.settings.tab, len(settingsTitles)-1)
	}
	m.Update(testKey(tea.KeyEscape))
	if m.settings.open {
		t.Fatal("esc did not close the settings panel")
	}
	if m.sending || m.focusMode {
		t.Fatal("esc leaked past the panel")
	}
}

func TestSettingsCommandOpensPanel(t *testing.T) {
	t.Setenv("INVOKR_HOME", t.TempDir())
	m := newTestModelWithHiddenLogs()
	if _, ok := m.runCommand("/settings"); !ok || !m.settings.open {
		t.Fatal("/settings did not open the panel")
	}
}

func TestSettingsEveryTabShowsTabHint(t *testing.T) {
	m := openSettingsModel(t)
	for tab := range settingsTitles {
		m.settings.tab = tab
		view := ansi.Strip(m.settingsView(""))
		if !strings.Contains(view, "ctrl+←/→ tabs") || !strings.Contains(view, settingsTitles[tab]) {
			t.Fatalf("tab %d view lacks the tab hint:\n%s", tab, view)
		}
	}
}

func TestSettingsViewFieldCallsSetter(t *testing.T) {
	m := openSettingsModel(t)
	m.settings.forms[0].NextField() // past the theme list
	m.Update(testKey(tea.KeyRight)) // mouse: on -> off
	if m.mouseMode != mouseOff {
		t.Fatalf("mouse mode = %v, want off", m.mouseMode)
	}
	if got := loadPrefs(m.prefsPath).MouseMode; got != "off" {
		t.Fatalf("saved mouse mode = %q, want off", got)
	}
}

func TestSettingsSessionModeReachesPolicy(t *testing.T) {
	m := openSettingsModel(t)
	m.Update(testModifiedKey(tea.KeyRight, tea.ModCtrl))
	*m.settings.fields[1][1].value = "auto" // the Mode select
	m.Update(struct{}{})
	if m.policy.Mode() != approval.Auto {
		t.Fatalf("mode = %s, want auto", m.policy.Mode())
	}
}

func TestSettingsProfileSelectSwitches(t *testing.T) {
	home := t.TempDir()
	dir := config.ProfilesDir(home)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "fast.md"), []byte("---\nmodel: m-fast\n---\nbe fast\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := newTestModelWithHiddenLogs()
	m.width, m.height = 120, 40
	t.Setenv("INVOKR_HOME", home)
	m.openSettings()
	m.settings.tab = slices.Index(settingsTitles, "Profiles")
	m.Update(testKey(tea.KeyRight)) // (current) -> fast
	if got := currentModel(m.session); got != "m-fast" {
		t.Fatalf("model after profile switch = %q, want m-fast", got)
	}
}

// /context was too easy to mistype as /compact, so the command is /usage and no
// /context alias is kept: the old name must read as an unknown command.
func TestUsageCommandReplacesContext(t *testing.T) {
	if findCommand("usage") == nil {
		t.Fatal("/usage missing")
	}
	if findCommand("context") != nil {
		t.Fatal("/context still registered; want it renamed to /usage")
	}
	m := newTestModelWithHiddenLogs()
	m.runCommand("/context")
	if last := m.chatLog.messages[len(m.chatLog.messages)-1].text; !strings.Contains(last, "unknown command") {
		t.Fatalf("/context reply = %q, want unknown command", last)
	}
}

// The Setup tab edits the file, so an INVOKR_* override in the environment must
// not appear as its value: Save would write the temporary override to disk.
func TestSettingsSetupReadsFileNotEnv(t *testing.T) {
	home := t.TempDir()
	t.Setenv("INVOKR_HOME", home)
	t.Setenv("INVOKR_MODEL", "env-override")
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"provider":{"base_url":"http://file:1/v1","model":"file-model"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	m := newTestModelWithHiddenLogs()
	m.width, m.height = 120, 40
	m.setupSettings()
	if got := m.settings.setup; got.model != "file-model" || got.baseURL != "http://file:1/v1" {
		t.Fatalf("setup draft = %+v, want the config file's values", got)
	}
}

func TestSettingsResetToolTemplatesWithoutSavingConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("INVOKR_HOME", home)
	if err := setup.WriteToolTemplates(home, false); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(setup.ToolTemplatesDir(home), "planner.json")
	if err := os.WriteFile(path, []byte(`{"edited":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	m := newTestModelWithHiddenLogs()
	m.settings.setup.resetTemplates = true
	m.saveSettingsTab(setupTab)
	data, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(data), "edited") {
		t.Fatalf("template was not reset: %s %v", data, err)
	}
	if _, err := os.Stat(config.DefaultConfigPath()); !os.IsNotExist(err) {
		t.Fatalf("reset wrote config.json: %v", err)
	}
}

func TestSettingsAutoTabTogglesNetwork(t *testing.T) {
	m := newTestModelWithHiddenLogs()
	m.width, m.height = 120, 40
	m.openSettings()
	m.settings.tab = autoTab
	*m.settings.fields[autoTab][1].value = "allow" // the Network select
	m.Update(struct{}{})
	if !m.policy.AutoNetwork() {
		t.Fatal("Auto mode tab did not allow network")
	}
	if m.policy.Publishing() {
		t.Fatal("network toggle changed publishing")
	}
}

func TestSettingsSetupCompaction(t *testing.T) {
	for _, tt := range []struct {
		name, agent string
		edit        func(*setupDraft)
		auto        bool   // the switch as opened
		percent     string // the percent as opened
		want        int    // the percent in the file after saving
		message     string
	}{
		{"no percent stays automatic", `{"max_turns":7}`, nil, true, "", 0, "setup saved"},
		{"percent is kept", `{"context_compact_percent":85}`, nil, false, "85", 85, "setup saved"},
		{"switch to automatic", `{"context_compact_percent":85}`, func(s *setupDraft) { s.compactAuto = true }, false, "85", 0, "setup saved"},
		{"switch to fixed", `{"max_turns":7}`, func(s *setupDraft) { s.compactAuto, s.compactPercent = false, "90" }, true, "", 90, "setup saved"},
		{"above the file's warning", `{"context_warning_percent":95,"context_compact_percent":99}`, func(s *setupDraft) { s.compactPercent = "85" }, false, "99", 85, "setup saved"},
		{"lowest percent", `{"context_warning_percent":95,"context_compact_percent":99}`, func(s *setupDraft) { s.compactPercent = "1" }, false, "99", 1, "setup saved"},
		{"file with the warning too high", `{"context_warning_percent":90,"context_compact_percent":85}`, nil, false, "85", 85, "setup saved"},
		{"bad percent is refused", `{"context_compact_percent":85}`, func(s *setupDraft) { s.compactPercent = "100" }, false, "85", 85, "1 to 99"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("INVOKR_HOME", t.TempDir())
			path := config.DefaultConfigPath()
			if err := os.WriteFile(path, []byte(`{"agent":`+tt.agent+`}`), 0o600); err != nil {
				t.Fatal(err)
			}
			m := newTestModelWithHiddenLogs()
			m.width, m.height = 120, 40
			m.setupSettings()
			draft := &m.settings.setup
			if draft.compactAuto != tt.auto || draft.compactPercent != tt.percent {
				t.Fatalf("opened with automatic %v, percent %q", draft.compactAuto, draft.compactPercent)
			}
			if tt.edit != nil {
				tt.edit(draft)
			}
			draft.save = true
			m.saveSettingsTab(setupTab)
			cfg, _, err := fsutil.ReadJSON[config.AppConfig](path)
			if err != nil || cfg.Agent.ContextCompactPercent != tt.want {
				t.Fatalf("saved percent = %d (%v), want %d", cfg.Agent.ContextCompactPercent, err, tt.want)
			}
			if err := cfg.Validate(nil); err != nil {
				t.Fatalf("saved a file that does not load: %v", err)
			}
			if got := ansi.Strip(m.View().Content); !strings.Contains(got, tt.message) {
				t.Fatalf("no %q in:\n%s", tt.message, got)
			}
			data, _ := os.ReadFile(path)
			if tt.want == 0 && strings.Contains(string(data), "context_compact_percent") {
				t.Fatalf("automatic wrote a percent: %s", data)
			}
		})
	}
}

func TestSettingsCompactPercentValidation(t *testing.T) {
	for _, tt := range []struct {
		draft setupDraft
		ok    bool
	}{
		{setupDraft{compactAuto: true, compactPercent: "nonsense"}, true},
		{setupDraft{compactPercent: "1"}, true},
		{setupDraft{compactPercent: "99"}, true},
		{setupDraft{compactPercent: ""}, false},
		{setupDraft{compactPercent: "0"}, false},
		{setupDraft{compactPercent: "100"}, false},
		{setupDraft{compactPercent: "85.5"}, false},
	} {
		if _, err := tt.draft.compaction(); (err == nil) != tt.ok {
			t.Errorf("%+v: error = %v, want ok %v", tt.draft, err, tt.ok)
		}
	}
}

// Every Setup field is in view when it has the focus, also on a short terminal.
func TestSettingsSetupScrollsToSave(t *testing.T) {
	m := openSettingsModel(t)
	m.height = 24
	m.settings.tab = setupTab
	m.buildSettingsTab(setupTab)
	for range 7 {
		m.settings.forms[setupTab].NextField()
	}
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "Write config.json?") {
		t.Fatalf("the Save field is out of view:\n%s", got)
	}
}

// settle runs cmd and what follows from it, as the program loop does. A command
// that waits (the cursor's blink) is left out.
func settle(m *model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	result := make(chan tea.Msg, 1)
	go func() { result <- cmd() }()
	select {
	case msg := <-result:
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, c := range batch {
				settle(m, c)
			}
		} else if msg != nil {
			_, next := m.Update(msg)
			settle(m, next)
		}
	case <-time.After(100 * time.Millisecond):
	}
}

// A refused percent says why next to the field, also on a short terminal.
func TestSettingsCompactPercentShowsTheError(t *testing.T) {
	m := openSettingsModel(t)
	m.height = 24
	m.settings.tab = setupTab
	settle(m, m.buildSettingsTab(setupTab))
	for range 3 {
		settle(m, m.settings.forms[setupTab].NextField())
	}
	press := func(k tea.KeyPressMsg) string {
		_, cmd := m.Update(k)
		settle(m, cmd)
		return ansi.Strip(m.View().Content)
	}
	const refusal = "enter a whole number from 1 to 99"
	if got := ansi.Strip(m.View().Content); strings.Contains(got, refusal) {
		t.Fatalf("automatic shows an error:\n%s", got)
	}
	press(testKey(tea.KeyRight)) // Automatic -> Fixed percent
	press(testKey(tea.KeyEnter))
	if got := press(testKey(tea.KeyEnter)); !strings.Contains(got, "Compact at %") || !strings.Contains(got, refusal) {
		t.Fatalf("no reason in view for the empty percent:\n%s", got)
	}
	press(tea.KeyPressMsg{Code: '8', Text: "8"})
	if got := press(tea.KeyPressMsg{Code: '5', Text: "5"}); strings.Contains(got, refusal) || !strings.Contains(got, "85") {
		t.Fatalf("85 is still refused:\n%s", got)
	}
}
