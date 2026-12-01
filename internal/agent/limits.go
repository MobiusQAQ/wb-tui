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
	// With a token budget in place the message count is only a safety net: an
	// 80-message window used to bind before the budget did, so raising /budget had
	// no visible effect on long sessions. 150 messages is the new floor in budget
	// mode; an explicit ContextWindowMsgs above it still wins.
	DefaultContextWindowMsgsBudgeted = 150

	// A single request should stay well inside any model window. 24k tokens
	// holds a long tail of conversation plus elided tool output, and keeps
	// prefill cheap enough that long agent loops stay responsive.
	DefaultContextBudgetTokens = 24000
	// Compact the stored session once it grows past this.
	DefaultAutoCompactThresholdTokens = 40000

	// Compaction is now driven by the model window rather than a fixed 40k:
	// before a turn, compact once the stored history passes this share of the
	// window; during a turn, once it passes the mid-turn share. A fixed 40k was
	// chosen against a 24k request budget, which made 1M-window models compact
	// 10x more often than necessary.
	DefaultCompactPreSendRatio = 0.30
	DefaultCompactMidTurnRatio = 0.70
	// CompactTokenCap bounds a single summarisation call: the summary prompt
	// carries the middle of the transcript, and a multi-hundred-k token call is
	// slow and expensive even on a 1M window.
	DefaultCompactTokenCap = 200000
	// Model window used when the model profile is unknown.
	DefaultModelWindowTokens = 128000
)

// Environment variable names. Prefixed with WB_ to match wb.ChatTimeout setttings
// (WB_CLI_TIMEOUT_MS / WORKBUDDY_TIMEOUT_MS).
const (
	EnvCmdTimeoutMs              = "WB_CMD_TIMEOUT_MS"
	EnvMaxToolOutputRunes        = "WB_MAX_TOOL_OUTPUT_RUNES"
	EnvMaxCmdOutputBytes         = "WB_MAX_CMD_OUTPUT_BYTES"
	EnvMaxToolRounds             = "WB_MAX_TOOL_ROUNDS"
	EnvContextWindowMsgs         = "WB_CONTEXT_WINDOW_MSGS"
	EnvContextWindowMsgsBudgeted = "WB_CONTEXT_WINDOW_MSGS_BUDGETED"
	EnvContextBudget             = "WB_CONTEXT_BUDGET_TOKENS"
	EnvAutoCompactTokens         = "WB_AUTO_COMPACT_TOKENS"
	EnvCompactRatioPre           = "WB_COMPACT_RATIO_PRE"
	EnvCompactRatioMid           = "WB_COMPACT_RATIO_MID"
	EnvCompactTokenCap           = "WB_COMPACT_TOKEN_CAP"
	EnvCompactMinMiddle          = "WB_COMPACT_MIN_MIDDLE_TOKENS"
	EnvExploreRemindRounds       = "WB_EXPLORE_REMIND_ROUNDS"
	EnvModelWindowTokens         = "WB_MODEL_WINDOW_TOKENS"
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
		{EnvContextWindowMsgsBudgeted, cfg.ContextWindowMsgsBudgeted, 8, maxContextWindowMsgs, func(v int) {
			ContextWindowMsgsBudgeted = v
		}},
		{EnvContextBudget, cfg.ContextBudgetTokens, 2000, maxContextBudget, func(v int) {
			ContextBudgetTokens = v
		}},
		{EnvAutoCompactTokens, cfg.AutoCompactThresholdTokens, 4000, maxContextBudget, func(v int) {
			AutoCompactThresholdTokens = v
		}},
		{EnvCompactTokenCap, cfg.CompactTokenCap, 8000, maxContextBudget, func(v int) {
			CompactTokenCap = v
		}},
		{EnvCompactMinMiddle, cfg.CompactMinMiddleTokens, 800, maxContextBudget, func(v int) {
			MinCompactMiddleTokens = v
		}},
		{EnvExploreRemindRounds, cfg.ExploreRemindRounds, 1, 200, func(v int) {
			ExploreWarnRounds = v
			if ExploreHardRounds < v*2 {
				ExploreHardRounds = v * 2
			}
		}},
		{EnvModelWindowTokens, cfg.ModelWindowTokens, 8000, 4000000, func(v int) {
			ModelWindowTokens = v
		}},
	}
	// Float ratios (env wins over config, as with the int limits).
	if cfg.CompactPreSendRatio > 0.05 && cfg.CompactPreSendRatio < 0.95 {
		CompactPreSendRatio = cfg.CompactPreSendRatio
	}
	if cfg.CompactMidTurnRatio > 0.05 && cfg.CompactMidTurnRatio < 0.99 {
		CompactMidTurnRatio = cfg.CompactMidTurnRatio
	}
	if raw := strings.TrimSpace(os.Getenv(EnvCompactRatioPre)); raw != "" {
		if f, err := strconv.ParseFloat(raw, 64); err == nil && f > 0.05 && f < 0.95 {
			CompactPreSendRatio = f
		}
	}
	if raw := strings.TrimSpace(os.Getenv(EnvCompactRatioMid)); raw != "" {
		if f, err := strconv.ParseFloat(raw, 64); err == nil && f > 0.05 && f < 0.99 {
			CompactMidTurnRatio = f
		}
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
	ContextWindowMsgsBudgeted = DefaultContextWindowMsgsBudgeted
	ContextBudgetTokens = DefaultContextBudgetTokens
	AutoCompactThresholdTokens = DefaultAutoCompactThresholdTokens
	CompactPreSendRatio = DefaultCompactPreSendRatio
	CompactMidTurnRatio = DefaultCompactMidTurnRatio
	CompactTokenCap = DefaultCompactTokenCap
	MinCompactMiddleTokens = 6000
	ExploreWarnRounds = DefaultExploreWarnRounds
	ExploreHardRounds = DefaultExploreHardRounds
	ModelWindowTokens = DefaultModelWindowTokens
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
