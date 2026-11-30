package agent

import (
	"testing"
	"time"

	"github.com/MobiusQAQ/wb-tui/internal/wb"
)

func resetForTest(t *testing.T) {
	t.Helper()
	ResetLimits()
	for _, k := range []string{
		EnvCmdTimeoutMs, EnvMaxToolOutputRunes, EnvMaxCmdOutputBytes,
		EnvMaxToolRounds, EnvContextWindowMsgs,
	} {
		t.Setenv(k, "")
	}
	t.Cleanup(ResetLimits)
}

func TestDefaultsAreHistoricalValues(t *testing.T) {
	resetForTest(t)
	ResetLimits()
	if CmdTimeout != 60*time.Second {
		t.Fatalf("CmdTimeout default = %v", CmdTimeout)
	}
	if MaxToolOutputRunes != DefaultMaxToolOutputRunes || MaxCmdOutputBytes != 20000 {
		t.Fatalf("output caps = %d/%d", MaxToolOutputRunes, MaxCmdOutputBytes)
	}
	if DefaultMaxToolOutputRunes != 3000 {
		t.Fatalf("tool output cap should stay small enough to leave room for history: %d", DefaultMaxToolOutputRunes)
	}
	if MaxToolRounds != 500 || ContextWindowMsgs != 80 {
		t.Fatalf("rounds/window = %d/%d", MaxToolRounds, ContextWindowMsgs)
	}
}

func TestApplyLimitsFromConfig(t *testing.T) {
	resetForTest(t)
	ApplyLimits(wb.TUIConfig{
		CommandTimeoutMs:   600000,
		MaxToolOutputRunes: 64000,
		MaxCmdOutputBytes:  200000,
		MaxToolRounds:      1200,
		ContextWindowMsgs:  200,
	})
	if CmdTimeout != 10*time.Minute {
		t.Fatalf("CmdTimeout = %v, want 10m", CmdTimeout)
	}
	if MaxToolOutputRunes != 64000 || MaxCmdOutputBytes != 200000 {
		t.Fatalf("caps = %d/%d", MaxToolOutputRunes, MaxCmdOutputBytes)
	}
	if MaxToolRounds != 1200 || ContextWindowMsgs != 200 {
		t.Fatalf("rounds/window = %d/%d", MaxToolRounds, ContextWindowMsgs)
	}
}

func TestEnvOverridesConfig(t *testing.T) {
	resetForTest(t)
	t.Setenv(EnvCmdTimeoutMs, "1800000")
	t.Setenv(EnvMaxToolRounds, "50")
	ApplyLimits(wb.TUIConfig{CommandTimeoutMs: 60000, MaxToolRounds: 500})
	if CmdTimeout != 30*time.Minute {
		t.Fatalf("env should win: CmdTimeout = %v", CmdTimeout)
	}
	if MaxToolRounds != 50 {
		t.Fatalf("env should win: rounds = %d", MaxToolRounds)
	}
}

func TestInvalidValuesIgnored(t *testing.T) {
	resetForTest(t)
	// zero / negative / over ceiling / non-numeric env must not apply
	ApplyLimits(wb.TUIConfig{
		CommandTimeoutMs:   0,
		MaxToolOutputRunes: -5,
		MaxCmdOutputBytes:  10 * 1000 * 1000, // above ceiling
		MaxToolRounds:      0,
		ContextWindowMsgs:  0,
	})
	if CmdTimeout != DefaultCmdTimeout {
		t.Fatalf("zero should be ignored, got %v", CmdTimeout)
	}
	if MaxToolOutputRunes != DefaultMaxToolOutputRunes {
		t.Fatalf("negative should be ignored, got %d", MaxToolOutputRunes)
	}
	if MaxCmdOutputBytes != DefaultMaxCmdOutputBytes {
		t.Fatalf("over-ceiling should be ignored, got %d", MaxCmdOutputBytes)
	}
	if MaxToolRounds != DefaultMaxToolRounds || ContextWindowMsgs != DefaultContextWindowMsgs {
		t.Fatalf("zero rounds/window applied: %d/%d", MaxToolRounds, ContextWindowMsgs)
	}

	t.Setenv(EnvMaxToolRounds, "not-a-number")
	ApplyLimits(wb.TUIConfig{MaxToolRounds: 900})
	if MaxToolRounds != 900 {
		t.Fatalf("bad env should fall back to config, got %d", MaxToolRounds)
	}
}

func TestContextWindowAffectsTrimming(t *testing.T) {
	resetForTest(t)
	ResetLimits()
	// Legacy count-only mode: with a token budget active the count is only a
	// safety net (see TestBudgetModeRaisesMessageWindow).
	ContextBudgetTokens = 0
	ContextWindowMsgs = 3
	msgs := []wb.Message{{Role: "system", Content: "sys"}}
	for i := 0; i < 10; i++ {
		msgs = append(msgs, wb.Message{Role: "user", Content: "m"})
	}
	out := windowMessages(msgs)
	// 1 system + at most 3 non-system
	if len(out) != 4 {
		t.Fatalf("windowMessages len = %d, want 4", len(out))
	}
	if out[0].Role != "system" {
		t.Fatalf("system must stay first, got %q", out[0].Role)
	}
}
