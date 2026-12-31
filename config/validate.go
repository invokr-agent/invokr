package config

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/invokr-agent/invokr/constants"

	"go.uber.org/zap"
)

// Validate rejects config values WithDefaults cannot repair — negative
// timeouts, retries, and turn budgets — and warns (without failing) about
// configured directories that do not exist, so a typo'd path surfaces at
// startup instead of silently yielding empty skills/agents/toolbox sets.
// Call it after WithDefaults; logger may be nil (warnings dropped).
func (c AppConfig) Validate(logger *zap.Logger) error {
	if err := c.Agent.ValidateModelOptions(); err != nil {
		return err
	}
	if err := validateContextPercents(c.Agent.ContextWarningPercent, c.Agent.ContextCompactPercent); err != nil {
		return err
	}
	checks := []struct {
		name     string
		negative bool
	}{
		{"provider.http_timeout", c.Provider.HTTPTimeout < 0},
		{"provider.stall_timeout", c.Provider.StallTimeout < 0},
		{"provider.max_retries", c.Provider.MaxRetries < 0},
		{"agent.max_turns", c.Agent.MaxTurns < 0},
		{"agent.run_timeout", c.Agent.RunTimeout < 0},
		{"agent.max_request_tokens", c.Agent.MaxRequestTokens < 0},
		{"agent.tool_result_max_tokens", c.Agent.ToolResultMaxTokens < 0},
		{"memory.zerfoo.request_timeout_ms", c.Memory.Zerfoo.RequestTimeoutMS < 0},
		{"toolbox.exec_timeout_ms", c.Toolbox.ExecTimeoutMS < 0},
		{"code_interpreter.default_timeout_ms", c.CodeInterpreter.DefaultTimeoutMS < 0},
		{"code_interpreter.max_timeout_ms", c.CodeInterpreter.MaxTimeoutMS < 0},
	}
	for _, check := range checks {
		if check.negative {
			return fmt.Errorf("config: %s must not be negative", check.name)
		}
	}
	if tokens := c.Agent.ToolResultMaxTokens; tokens != 0 && tokens < constants.ToolResultMinTokens {
		return fmt.Errorf("config: agent.tool_result_max_tokens must be at least %d", constants.ToolResultMinTokens)
	}
	if err := errors.Join(validateUpdateChannel(c.UpdateChannel), validateTurnBudget(c.Agent), validateMCP(c.MCP.Servers), validateToolResultStrategies(c.Agent), validateWorkspaceReads(c.Workspace.Reads)); err != nil {
		return err
	}
	logger = cmp.Or(logger, zap.NewNop())
	// A default dir that does not exist yet is a fresh install, not a typo.
	def := AppConfig{}.WithDefaults()
	warnMissingDir(logger, "skills.dir", c.Skills.Dir, def.Skills.Dir)
	warnMissingDir(logger, "agents.dir", c.Agents.Dir, def.Agents.Dir)
	warnMissingDir(logger, "toolbox.dir", c.Toolbox.Dir, def.Toolbox.Dir)
	return nil
}

// validateContextPercents checks the percentages that are set; 0 is not set.
func validateContextPercents(warning, compact int) error {
	for _, field := range []struct {
		name    string
		percent int
	}{{"warning", warning}, {"compact", compact}} {
		if field.percent < 0 || field.percent > 99 {
			return fmt.Errorf("config: agent.context_%s_percent is %d, allowed is 1 to 99; leave it out for automatic", field.name, field.percent)
		}
	}
	if warning != 0 && compact != 0 && warning >= compact {
		return fmt.Errorf("config: agent.context_warning_percent is %d, it must be below agent.context_compact_percent (%d); leave it out for automatic", warning, compact)
	}
	return nil
}

func validateUpdateChannel(channel string) error {
	if channel != "" && channel != "stable" && channel != "edge" {
		return fmt.Errorf("config: update_channel must be stable or edge, got %q", channel)
	}
	return nil
}

func validateWorkspaceReads(reads string) error {
	if reads != "" && reads != ReadsWorkspace && reads != ReadsAsk {
		return fmt.Errorf("config: workspace.reads must be %q or %q, got %q", ReadsWorkspace, ReadsAsk, reads)
	}
	return nil
}

// validateTurnBudget rejects weights the budget cannot mean: a read turn may
// cost between nothing and a full turn, and the hard ceiling may not sit below
// the budget it is meant to bound. Zero is "unset" for both — WithDefaults
// fills it in with cmp.Or — so only a negative weight is rejected.
func validateTurnBudget(agent AgentConfig) error {
	if agent.ReadTurnWeight < 0 || agent.ReadTurnWeight > 1 {
		return fmt.Errorf("config: agent.read_turn_weight must be between 0 and 1")
	}
	if agent.HardTurnMultiplier != 0 && agent.HardTurnMultiplier < 1 {
		return fmt.Errorf("config: agent.hard_turn_multiplier must be at least 1")
	}
	return nil
}

// validateMCP enforces that each enabled server names exactly one transport:
// a stdio Command or an HTTP URL, never both and never neither.
func validateMCP(servers map[string]MCPServerConfig) error {
	for name, server := range servers {
		if !server.Enabled {
			continue
		}
		hasCommand, hasURL := strings.TrimSpace(server.Command) != "", strings.TrimSpace(server.URL) != ""
		if hasCommand == hasURL {
			return fmt.Errorf("config: mcp.servers.%s must set exactly one of command or url", name)
		}
	}
	return nil
}

// validateToolResultStrategies rejects unknown oversize-strategy names so a
// typo surfaces at startup instead of silently falling back to the default.
func validateToolResultStrategies(agent AgentConfig) error {
	valid := func(name string) bool {
		return name == "" || name == constants.ToolResultStrategySpill || name == constants.ToolResultStrategyCap
	}
	if !valid(agent.ToolResultStrategy) {
		return fmt.Errorf("config: agent.tool_result_strategy %q is not a known strategy", agent.ToolResultStrategy)
	}
	for tool, name := range agent.ToolResultStrategies {
		if !valid(name) {
			return fmt.Errorf("config: agent.tool_result_strategies.%s %q is not a known strategy", tool, name)
		}
	}
	return nil
}

func warnMissingDir(logger *zap.Logger, key, dir, defaultDir string) {
	if dir == "" || dir == defaultDir || freshDefaultLayout(dir, defaultDir) {
		return
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		logger.Warn("configured directory does not exist", zap.String("key", key), zap.String("dir", dir))
	}
}

// freshDefaultLayout reports the default directory under another home
// (INVOKR_HOME): the home exists, its subdirectory just has not been created
// yet. A dir whose parent is missing too is still worth a warning.
func freshDefaultLayout(dir, defaultDir string) bool {
	if filepath.Base(dir) != filepath.Base(defaultDir) {
		return false
	}
	info, err := os.Stat(filepath.Dir(dir))
	return err == nil && info.IsDir()
}
