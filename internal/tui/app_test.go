package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/MobiusQAQ/wb-tui/internal/agent"
	tea "github.com/charmbracelet/bubbletea"
)

func TestTUIMockTurnWithToolApproval(t *testing.T) {
	t.Setenv("WORKBUDDY_ACP_MOCK", "1")
	t.Setenv("WORKBUDDY_CLI_HOME", t.TempDir())
	InitColorProfile()

	root := t.TempDir()
	m := NewModel(Options{
		Cwd:          root,
		Approval:     agent.PolicyStrict, // triggers permission prompt even on list_dir? wait: list_dir never prompts, let's check
		Mode:         "default",
		Theme:        "dark",
		MouseEnabled: false,
	})

	// Resize terminal window.
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = next.(Model)

	// Open /help modal and close with Esc.
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/help")})
	m = next.(Model)
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(Model)
	if m.modal != modalHelp {
		t.Fatalf("expected modalHelp, got %v", m.modal)
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(Model)
	if m.modal != modalNone {
		t.Fatalf("expected modal closed")
	}

	// Send a mock TOOL turn.
	m.composer.SetValue("run TOOL now")
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(Model)
	if !m.busy || cmd == nil {
		t.Fatalf("expected busy turn started")
	}

	deadline := time.Now().Add(3 * time.Second)
	for m.busy && time.Now().Before(deadline) {
		msg := cmd()
		next, cmd = m.Update(msg)
		m = next.(Model)
		if m.pendingPerm != nil {
			next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
			m = next.(Model)
		}
		if cmd == nil {
			break
		}
	}
	if m.busy {
		t.Fatalf("expected turn to finish within deadline")
	}
	view := m.View()
	if !strings.Contains(view, "已完成目录检查") {
		t.Fatalf("expected mock tool completion text in view, got:\n%s", view)
	}
}
