package wb

import (
	"encoding/json"
	"os"
	"path/filepath"
)

type TUIConfig struct {
	Model        string `json:"model,omitempty"`
	Effort       string `json:"effort,omitempty"`
	Approval     string `json:"approval,omitempty"`
	Mode         string `json:"mode,omitempty"`
	Theme        string `json:"theme,omitempty"`
	ShowThinking *bool  `json:"showThinking,omitempty"`
	VerboseTools *bool  `json:"verboseTools,omitempty"`
	MouseEnabled *bool  `json:"mouseEnabled,omitempty"`

	// Runtime limits. Omit to keep the built-in defaults; environment variables
	// (WB_CMD_TIMEOUT_MS, WB_MAX_TOOL_ROUNDS, ...) take precedence when set.
	CommandTimeoutMs   int `json:"commandTimeoutMs,omitempty"`
	MaxToolOutputRunes int `json:"maxToolOutputRunes,omitempty"`
	MaxCmdOutputBytes  int `json:"maxCmdOutputBytes,omitempty"`
	MaxToolRounds      int `json:"maxToolRounds,omitempty"`
	ContextWindowMsgs  int `json:"contextWindowMsgs,omitempty"`
	// Message-count floor used when contextBudgetTokens is active (default 150).
	ContextWindowMsgsBudgeted int `json:"contextWindowMsgsBudgeted,omitempty"`
	// Per-request token budget and the stored-history threshold that triggers
	// automatic compaction. Env: WB_CONTEXT_BUDGET_TOKENS / WB_AUTO_COMPACT_TOKENS.
	ContextBudgetTokens        int `json:"contextBudgetTokens,omitempty"`
	AutoCompactThresholdTokens int `json:"autoCompactThresholdTokens,omitempty"`
	// Compaction is driven by the model window; these bound a single pass.
	CompactPreSendRatio float64 `json:"compactPreSendRatio,omitempty"`
	CompactMidTurnRatio float64 `json:"compactMidTurnRatio,omitempty"`
	CompactTokenCap     int     `json:"compactTokenCap,omitempty"`
	// Least middle content worth summarising (default 6000 tokens).
	CompactMinMiddleTokens int `json:"compactMinMiddleTokens,omitempty"`
	// Rounds without any file mutation before the model is reminded to land a
	// deliverable (0 disables; env WB_EXPLORE_REMIND_ROUNDS).
	ExploreRemindRounds int `json:"exploreRemindRounds,omitempty"`
	ModelWindowTokens   int `json:"modelWindowTokens,omitempty"`
}

func ConfigFilePath() string {
	return filepath.Join(CliHome(), "tui-config.json")
}

func LoadTUIConfig() TUIConfig {
	data, err := os.ReadFile(ConfigFilePath())
	if err != nil {
		return TUIConfig{}
	}
	var cfg TUIConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return TUIConfig{}
	}
	return cfg
}

func SaveTUIConfig(cfg TUIConfig) error {
	if err := os.MkdirAll(CliHome(), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeFileAtomic(ConfigFilePath(), data, 0o600)
}
