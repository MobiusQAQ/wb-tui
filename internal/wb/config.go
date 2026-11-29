package wb

import (
	"encoding/json"
	"fmt"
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
	target := ConfigFilePath()
	tmp := fmt.Sprintf("%s.%d.tmp", target, os.Getpid())
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, target)
}
