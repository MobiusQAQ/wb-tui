package tui

import (
	"testing"

	"github.com/MobiusQAQ/wb-tui/internal/agent"
	tea "github.com/charmbracelet/bubbletea"
)

func TestPopupWindowKeepsSelectionVisible(t *testing.T) {
	const total = 20
	for selected := 0; selected < total; selected++ {
		start, end := popupWindow(total, selected)
		if end-start > popupVisibleRows {
			t.Fatalf("selected=%d renders %d rows (max %d)", selected, end-start, popupVisibleRows)
		}
		if selected < start || selected >= end {
			t.Fatalf("selected=%d is outside the rendered window [%d,%d)", selected, start, end)
		}
		if start < 0 || end > total {
			t.Fatalf("selected=%d produced invalid window [%d,%d)", selected, start, end)
		}
	}
	// Short lists are rendered whole and clamped selections do not panic.
	if start, end := popupWindow(3, 2); start != 0 || end != 3 {
		t.Fatalf("short list: got [%d,%d)", start, end)
	}
	if start, end := popupWindow(0, 5); start != 0 || end != 0 {
		t.Fatalf("empty list: got [%d,%d)", start, end)
	}
}

// A permission request that arrives while a panel is open must not be granted by
// the Enter/Esc keys that belong to the panel.
func TestModalDoesNotSwallowPermissionAnswer(t *testing.T) {
	t.Setenv("WORKBUDDY_CLI_HOME", t.TempDir())
	InitColorProfile()

	m := NewModel(Options{
		Cwd:      t.TempDir(),
		Mode:     "default",
		Theme:    "dark",
		Approval: agent.PolicyAsk,
	})
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = next.(Model)

	reply := make(chan agent.PermissionDecision, 1)
	m.modal = modalHelp
	m.pendingPerm = &agent.PermissionRequest{
		ToolCallID: "call-1",
		ToolName:   "write_file",
		Title:      "write_file note.txt",
		Reply:      reply,
	}

	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(Model)
	if m.pendingPerm == nil {
		t.Fatal("Enter on an open panel resolved the permission request")
	}
	if m.modal != modalNone {
		t.Fatal("expected the help panel to close on Enter")
	}
	select {
	case d := <-reply:
		t.Fatalf("permission answered while the panel was open: %v", d)
	default:
	}

	// With the panel gone, the documented keys work again.
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	m = next.(Model)
	if m.pendingPerm != nil {
		t.Fatal("expected y to resolve the permission request")
	}
	select {
	case d := <-reply:
		if d != agent.PermAllowOnce {
			t.Fatalf("expected allow-once, got %v", d)
		}
	default:
		t.Fatal("expected a decision on the reply channel")
	}
}
