package agent

import (
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/MobiusQAQ/wb-tui/internal/wb"
)

// Built-in defaults. These are the historical hardcoded values; they remain the
// fallback when neither the config file nor the environment overrides them.
const (
	DefaultCmdTimeout = 60 * time.Second
	// A single tool result should not eat a large slice of the request budget:
	// with a 24k-token window, 3000 runes is already ~10% of one request. Longer
	// output is spilled to disk and referenced by path (see capToolOutput).
	DefaultMaxToolOutputRunes = 3000
	DefaultMaxCmdOutputBytes  = 20000
	DefaultMaxToolRounds      = 500
	DefaultContextWindowMsgs  = 80

	// A single request should stay well inside any model window. 24k tokens
	// holds a long tail of conversation plus elided tool output, and keeps
	// prefill cheap enough that long agent loops stay responsive.
	DefaultContextBudgetTokens = 24000
	// Compact the stored session once it grows past this.
	DefaultAutoCompactThresholdTokens = 40000
)

// Environment variable names. Prefixed with WB_ to match wb.ChatTimeout setttings
// (WB_CLI_TIMEOUT_MS / WORKBUDDY_TIMEOUT_MS).
const (
	EnvCmdTimeoutMs       = "WB_CMD_TIMEOUT_MS"
	EnvMaxToolOutputRunes = "WB_MAX_TOOL_OUTPUT_RUNES"
	EnvMaxCmdOutputBytes  = "WB_MAX_CMD_OUTPUT_BYTES"
	EnvMaxToolRounds      = "WB_MAX_TOOL_ROUNDS"
	EnvContextWindowMsgs  = "WB_CONTEXT_WINDOW_MSGS"
	EnvContextBudget      = "WB_CONTEXT_BUDGET_TOKENS"
	EnvAutoCompactTokens  = "WB_AUTO_COMPACT_TOKENS"
)

// Upper bounds guard against a typo turning into a runaway process.
const (
	maxCmdTimeoutMs      = 30 * 60 * 1000 // 30 minutes
	maxToolOutputRunes   = 200000
	maxCmdOutputBytes    = 2000000
	maxToolRounds        = 5000
	maxContextWindowMsgs = 4000
	maxContextBudget     = 400000
)

// ApplyLimits overrides the runtime limits below with values from the TUI config
// file, then from environment variables (environment wins). Invalid values
// (<= 0, or above the hard ceiling) are ignored so the previous value survives.
func ApplyLimits(cfg wb.TUIConfig) {
	overrides := []struct {
		envKey string
		cfgVal int
		min    int
		max    int
		apply  func(int)
	}{
		{EnvCmdTimeoutMs, cfg.CommandTimeoutMs, 1000, maxCmdTimeoutMs, func(v int) {
			CmdTimeout = time.Duration(v) * time.Millisecond
		}},
		{EnvMaxToolOutputRunes, cfg.MaxToolOutputRunes, 500, maxToolOutputRunes, func(v int) {
			MaxToolOutputRunes = v
		}},
		{EnvMaxCmdOutputBytes, cfg.MaxCmdOutputBytes, 1000, maxCmdOutputBytes, func(v int) {
			MaxCmdOutputBytes = v
		}},
		{EnvMaxToolRounds, cfg.MaxToolRounds, 1, maxToolRounds, func(v int) {
			MaxToolRounds = v
		}},
		{EnvContextWindowMsgs, cfg.ContextWindowMsgs, 8, maxContextWindowMsgs, func(v int) {
			ContextWindowMsgs = v
		}},
		{EnvContextBudget, cfg.ContextBudgetTokens, 2000, maxContextBudget, func(v int) {
			ContextBudgetTokens = v
		}},
		{EnvAutoCompactTokens, cfg.AutoCompactThresholdTokens, 4000, maxContextBudget, func(v int) {
			AutoCompactThresholdTokens = v
		}},
	}
	for _, o := range overrides {
		v := clampLimit(o.cfgVal, o.min, o.max)
		if envV := clampLimit(envInt(o.envKey), o.min, o.max); envV > 0 {
			v = envV
		}
		if v > 0 {
			o.apply(v)
		}
	}
}

// ResetLimits restores every limit to its built-in default. Useful for tests and
// for "/config reload" style flows that want a clean slate.
func ResetLimits() {
	CmdTimeout = DefaultCmdTimeout
	MaxToolOutputRunes = DefaultMaxToolOutputRunes
	MaxCmdOutputBytes = DefaultMaxCmdOutputBytes
	MaxToolRounds = DefaultMaxToolRounds
	ContextWindowMsgs = DefaultContextWindowMsgs
	ContextBudgetTokens = DefaultContextBudgetTokens
	AutoCompactThresholdTokens = DefaultAutoCompactThresholdTokens
	AutoCompactEnabled = true
}

func clampLimit(v, min, max int) int {
	if v < min || v > max {
		return 0
	}
	return v
}

func envInt(key string) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0
	}
	return n
}
