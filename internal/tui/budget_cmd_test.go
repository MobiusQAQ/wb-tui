package tui

import (
	"strings"
	"testing"

	"github.com/MobiusQAQ/wb-tui/internal/agent"
	"github.com/MobiusQAQ/wb-tui/internal/wb"
)

// /budget must change the live limit, reject nonsense, and persist to config.
func TestBudgetCommand(t *testing.T) {
	home := t.TempDir()
	t.Setenv("WORKBUDDY_CLI_HOME", home)

	m := newTestModel(1)
	m.session.Model = "deepseek-v4-flash"
	old := agent.ContextBudgetTokens
	oldTh := agent.AutoCompactThresholdTokens
	defer func() {
		agent.ContextBudgetTokens = old
		agent.AutoCompactThresholdTokens = oldTh
	}()

	m.runSlashCommand("/budget 12000")
	if agent.ContextBudgetTokens != 12000 {
		t.Fatalf("budget = %d, want 12000", agent.ContextBudgetTokens)
	}
	cfg := wb.LoadTUIConfig()
	if cfg.ContextBudgetTokens != 12000 {
		t.Fatalf("config not persisted: %+v", cfg)
	}

	m.runSlashCommand("/budget 100") // below the floor
	if agent.ContextBudgetTokens != 12000 {
		t.Fatalf("invalid value must be rejected, got %d", agent.ContextBudgetTokens)
	}

	m.runSlashCommand("/budget off")
	if agent.ContextBudgetTokens != 0 {
		t.Fatalf("off should disable the budget, got %d", agent.ContextBudgetTokens)
	}

	// "/budget" with no argument only reports, never mutates
	agent.ContextBudgetTokens = 20000
	m.runSlashCommand("/budget")
	if agent.ContextBudgetTokens != 20000 {
		t.Fatalf("bare /budget must not change the value, got %d", agent.ContextBudgetTokens)
	}
}

// The footer must report usage against the budget, not the model window.
func TestFooterShowsBudgetUsage(t *testing.T) {
	m := newTestModel(1)
	old := agent.ContextBudgetTokens
	defer func() { agent.ContextBudgetTokens = old }()
	agent.ContextBudgetTokens = 20000
	m.session.Stats = &wb.SessionStats{TotalTokens: 12345, LastContextTokens: 5000}

	out := m.renderFooter()
	if !strings.Contains(out, "5.0k/20.0k") {
		t.Fatalf("footer should show used/budget, got %q", out)
	}
	if !strings.Contains(out, "25%") {
		t.Fatalf("footer should show budget percentage, got %q", out)
	}
}
