package setup

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/invokr-agent/invokr/config"
	"github.com/invokr-agent/invokr/constants"
	"github.com/invokr-agent/invokr/support/fsutil"
)

const (
	homeDirPerm    os.FileMode = 0o700
	configFilePerm os.FileMode = 0o600
	memoryFilePerm os.FileMode = 0o600

	DefaultToolboxDir        = constants.DefaultToolboxDir
	DefaultSkillsDir         = constants.DefaultSkillsDir
	DefaultProjectMemoryFile = constants.ProjectMemoryFilename

	DefaultHomePrompt      = "~/.invokr"
	DefaultProviderBaseURL = constants.DefaultProviderBaseURL
)

// defaultPersonaTemplate seeds PERSONA.md. It mirrors
// constants.DefaultAgentSystemPrompt exactly: that constant is the single
// source of truth for the base prompt, so a home with no PERSONA.md and a
// home seeded by setup render the same system prompt. TestPersonaTemplate*
// pins the two together. The runtime appends environment, working rules,
// tools and skills after it, so none of that belongs here.
const defaultPersonaTemplate = constants.DefaultAgentSystemPrompt

type Paths struct {
	HomeDir, ConfigPath, ToolboxDir, SkillsDir, MemoryDir, ProfilesDir, PersonaPath, UserMemoryPath, ProjectMemoryPath string
}

type Result struct {
	HomeDir, ConfigPath, PersonaPath           string
	HomeCreated, ConfigCreated, PersonaCreated bool
}

// Answers are the values the questionnaire collects and writes to the config.
type Answers struct {
	ProviderBaseURL string
	// Model is the default model id. Empty keeps the built-in default, which is
	// what an offline provider or one without /v1/models leaves behind.
	Model string
	// MemoryEnabled records whether built-in Zerfoo memory recall was enabled.
	// Models download lazily on first use, so setup performs no install step.
	MemoryEnabled bool
	// OutsideReads sets workspace.reads to "ask": read and file_search may
	// reach paths beyond the workspace after the user approves each one.
	OutsideReads bool
	// SyntaxTheme is the chroma stylesheet for fenced code. It is optional:
	// empty leaves the UI to pick one matching the terminal background.
	SyntaxTheme string
	// InstallSkills records whether the curated starter skills should be
	// installed from the default hub. Interactive-only: scripted runs stay
	// off the network and leave it false.
	InstallSkills bool
	// ResetToolTemplates replaces edited copies during an explicit setup run.
	ResetToolTemplates bool
}

type QuestionnaireResult struct {
	Result
	Answers
}

func PathsFor(homeDir string) Paths {
	return Paths{
		HomeDir: homeDir, MemoryDir: homeDir,
		ConfigPath:     filepath.Join(homeDir, constants.DefaultConfigFile),
		ToolboxDir:     filepath.Join(homeDir, DefaultToolboxDir),
		SkillsDir:      filepath.Join(homeDir, DefaultSkillsDir),
		ProfilesDir:    config.ProfilesDir(homeDir),
		PersonaPath:    config.PersonaPath(homeDir),
		UserMemoryPath: filepath.Join(homeDir, constants.UserMemoryFilename),
		// ProjectMemoryPath is the legacy global PROJECT.md. It is no longer
		// read: project memory is scoped per workspace under
		// <MemoryDir>/projects (markdown.ProjectDirFor). The file is left on
		// disk untouched.
		ProjectMemoryPath: filepath.Join(homeDir, DefaultProjectMemoryFile),
	}
}

func Ensure() (Result, error) { return EnsureAt(config.DefaultConfigDir()) }

// EnsureFirstRun runs the setup questionnaire when there is no config file yet
// and the session is interactive, so a fresh install is configured instead of
// silently getting defaults. Anything else (config already there, piped or
// scripted input) falls back to Ensure.
func EnsureFirstRun(in io.Reader, out io.Writer) (Result, error) {
	homeDir := config.DefaultConfigDir()
	exists, err := fsutil.Exists(PathsFor(homeDir).ConfigPath) // a home folder alone is not a setup
	if err != nil {
		return Result{}, err
	}
	if exists || !isTerminal(in) {
		if !exists {
			_, _ = fmt.Fprintln(os.Stderr, "no config yet; run `invokr setup`")
		}
		return EnsureAt(homeDir)
	}
	result, err := RunQuestionnaire(in, out)
	return result.Result, err
}

// isTerminal is replaced by tests, which have no terminal.
var isTerminal = fsutil.IsTerminal

func EnsureAt(homeDir string) (Result, error) { return ensureWith(homeDir, ensureDefaultConfig, false) }

// ensureWith is the shared body of EnsureAt and EnsureConfigured: ensure the
// home layout, write the config via writeConfig, then seed PERSONA.md.
func ensureWith(homeDir string, writeConfig func(path string) (bool, error), resetTemplates bool) (Result, error) {
	result, err := ensureHome(homeDir)
	if err != nil {
		return result, err
	}

	created, err := writeConfig(result.ConfigPath)
	if err != nil {
		return result, err
	}
	result.ConfigCreated = created
	created, err = ensurePersonaMarkdown(PathsFor(homeDir).PersonaPath)
	if err != nil {
		return result, err
	}
	result.PersonaCreated = created
	if err := WriteToolTemplates(homeDir, resetTemplates); err != nil {
		return result, err
	}
	return result, nil
}

func RunQuestionnaire(in io.Reader, out io.Writer) (QuestionnaireResult, error) {
	return RunQuestionnaireFrom(in, out, "")
}

// RunQuestionnaireFromExisting prefills questionnaire answers from the current
// config file before running the questionnaire. Existing values should not be
// silently replaced by first-run defaults.
func RunQuestionnaireFromExisting(in io.Reader, out io.Writer, baseURL string) (QuestionnaireResult, error) {
	if in == nil {
		return QuestionnaireResult{}, fmt.Errorf("input is required")
	}
	if out == nil {
		return QuestionnaireResult{}, fmt.Errorf("output is required")
	}
	cfg, existed, err := fsutil.ReadJSON[config.AppConfig](config.DefaultConfigPath())
	if err != nil {
		return QuestionnaireResult{}, fmt.Errorf("parse config %s: %w", config.DefaultConfigPath(), err)
	}
	answers := Answers{}
	if existed {
		answers = answersFromConfig(cfg)
	}
	return runQuestionnaire(in, out, baseURL, answers, existed)
}

// RunQuestionnaireFrom is RunQuestionnaire with the base URL question
// prefilled, e.g. from --base-url or INVOKR_BASE_URL; empty means the default.
func RunQuestionnaireFrom(in io.Reader, out io.Writer, baseURL string) (QuestionnaireResult, error) {
	return runQuestionnaire(in, out, baseURL, Answers{}, false)
}

// runQuestionnaire runs the questionnaire with optional answer prefills.
func runQuestionnaire(in io.Reader, out io.Writer, baseURL string, prefill Answers, prefilled bool) (QuestionnaireResult, error) {
	if in == nil {
		return QuestionnaireResult{}, fmt.Errorf("input is required")
	}
	if out == nil {
		return QuestionnaireResult{}, fmt.Errorf("output is required")
	}
	return runQuestionnaireHuh(in, out, wantsAccessible(in), baseURL, prefill, prefilled)
}

// answersFromConfig reads the raw config file and maps the settings that have
// setup questions onto questionnaire answers.
func answersFromConfig(cfg config.AppConfig) Answers {
	baseURL, model := cfg.Provider.Server()
	return Answers{
		ProviderBaseURL: baseURL,
		Model:           model,
		MemoryEnabled:   cfg.Memory.Zerfoo.Enabled,
		OutsideReads:    cfg.Workspace.Reads == config.ReadsAsk,
		SyntaxTheme:     cfg.UI.SyntaxTheme,
	}
}

func wantsAccessible(in io.Reader) bool { return accessibleMode(fsutil.IsTerminal(in)) }

// accessibleMode decides the mode from whether input is a terminal: anything
// that is not one, and any terminal too dumb to redraw. The TERM check
// mirrors huh.NewForm's own auto-enable, which the forms cannot rely on
// because they set the mode explicitly. It is split out from wantsAccessible
// so the TERM branch — which only decides anything when input *is* a
// terminal — is testable without a pty.
func accessibleMode(isTerminal bool) bool { return !isTerminal || os.Getenv("TERM") == "dumb" }

func EnsureConfigured(homeDir string, answers Answers) (Result, error) {
	return ensureWith(homeDir, func(path string) (bool, error) {
		return writeAnswers(path, answers)
	}, answers.ResetToolTemplates)
}

func ensureHome(homeDir string) (Result, error) {
	paths := PathsFor(homeDir)
	result := Result{HomeDir: paths.HomeDir, ConfigPath: paths.ConfigPath, PersonaPath: paths.PersonaPath}

	info, err := os.Stat(homeDir)
	switch {
	case err == nil:
		if !info.IsDir() {
			return result, fmt.Errorf("home path %q exists but is not a directory", homeDir)
		}
	case errors.Is(err, os.ErrNotExist):
		if err := os.MkdirAll(homeDir, homeDirPerm); err != nil {
			return result, err
		}
		result.HomeCreated = true
	default:
		return result, err
	}
	for _, dir := range []string{paths.ToolboxDir, paths.SkillsDir, paths.MemoryDir, paths.ProfilesDir} {
		if err := os.MkdirAll(dir, homeDirPerm); err != nil {
			return result, err
		}
	}
	return result, nil
}

// ensurePersonaMarkdown seeds PERSONA.md with the built-in default prompt
// so the base system prompt is an editable file from the first run on. Only an
// absent file is written; an existing one is the user's.
func ensurePersonaMarkdown(path string) (bool, error) {
	exists, err := fsutil.Exists(path)
	if err != nil || exists {
		return false, err
	}
	if err := os.WriteFile(path, []byte(defaultPersonaTemplate), memoryFilePerm); err != nil {
		return false, err
	}
	return true, nil
}

func ensureDefaultConfig(path string) (bool, error) {
	exists, err := fsutil.Exists(path)
	if err != nil || exists {
		return false, err
	}
	return true, config.SetSetupFields(path, DefaultProviderBaseURL, "", false)
}

// writeAnswers patches the answers into the config file. Everything setup did
// not ask about stays as it is, or stays absent and follows the defaults.
func writeAnswers(path string, answers Answers) (bool, error) {
	existing, existed, err := fsutil.ReadJSON[config.AppConfig](path)
	if err != nil {
		return false, fmt.Errorf("parse config %s: %w", path, err)
	}
	baseURL, _ := existing.Provider.Server()
	reads := config.ReadsWorkspace
	if answers.OutsideReads {
		reads = config.ReadsAsk
	}
	return !existed, errors.Join(
		config.SetSetupFields(path, cmp.Or(strings.TrimSpace(answers.ProviderBaseURL), baseURL, DefaultProviderBaseURL), strings.TrimSpace(answers.Model), answers.MemoryEnabled),
		config.SetWorkspaceReads(path, reads),
		config.SetSyntaxTheme(path, strings.TrimSpace(answers.SyntaxTheme)),
	)
}

// defaultHomePrompt is the home-path question's default. It honors
// INVOKR_HOME when the process was launched with one, so accepting the
// default from an isolated or scripted run writes into that home rather than
// the operator's real one (~/.invokr).
func defaultHomePrompt() string {
	if dir := config.Env("INVOKR_HOME"); dir != "" {
		return dir
	}
	return DefaultHomePrompt
}

func expandHomePath(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		path = defaultHomePrompt()
	}
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		if path == "~" {
			return home, nil
		}
		return filepath.Join(home, strings.TrimPrefix(path, "~/")), nil
	}
	return path, nil
}
