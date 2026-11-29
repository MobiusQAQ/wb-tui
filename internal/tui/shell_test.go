package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/MobiusQAQ/wb-tui/internal/agent"
	tea "github.com/charmbracelet/bubbletea"
)

func newShellTestModel(t *testing.T) Model {
	t.Helper()
	t.Setenv("WORKBUDDY_ACP_MOCK", "1")
	t.Setenv("WORKBUDDY_CLI_HOME", t.TempDir())
	InitColorProfile()
	root := t.TempDir()
	m := NewModel(Options{Cwd: root, Approval: agent.PolicyAsk, Mode: "default", Theme: "dark"})
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	return next.(Model)
}

// A queued message must be sent automatically when the current turn ends,
// without the user having to press empty Enter to insert it.
func TestQueuedMessagesAutoFlushOnTurnEnd(t *testing.T) {
	m := newShellTestModel(t)

	// Start a long-running turn so we can queue while busy.
	m.composer.SetValue("SLOW first turn")
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(Model)
	if !m.busy {
		t.Fatalf("expected busy turn started")
	}

	// Queue one message, without empty-Enter insert.
	m.composer.SetValue("auto-flushed-message")
	next, c := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(Model)
	if c != nil {
		t.Fatalf("queued message should not start a cmd, got %v", c)
	}
	if len(m.queuedMessages) != 1 {
		t.Fatalf("expected 1 queued, got %d", len(m.queuedMessages))
	}
	if !m.queueFlushPending {
		t.Fatalf("expected queueFlushPending armed on queue for auto-send")
	}

	// Simulate the current turn ending: feed EventTurnDone. The Update path
	// calls maybeFlushQueued, which must launch the queued turn immediately.
	next, cmd := m.Update(agentEventMsg{ev: agent.Event{Kind: agent.EventTurnDone}})
	m = next.(Model)
	if cmd == nil {
		t.Fatalf("expected auto-flush cmd when turn ends with queued messages")
	}
	if len(m.queuedMessages) != 0 {
		t.Fatalf("expected queue drained on auto-flush, got %d", len(m.queuedMessages))
	}
	if !m.busy {
		t.Fatalf("expected queued turn to start (busy=true)")
	}
	if view := m.View(); !strings.Contains(view, "auto-flushed-message") {
		t.Fatalf("expected queued text in transcript, got:\n%s", view)
	}

	// Let the flushed turn finish quickly (non-SLOW message).
	_ = pumpAgent(t, &m, cmd, 5*time.Second)
}

// Lone '!' toggles shell mode; in shell mode a line runs as a shell command;
// '!command' runs once without entering the mode.
func TestShellModeAndInlineCommand(t *testing.T) {
	m := newShellTestModel(t)

	// Lone '!' enters shell mode.
	m.composer.SetValue("!")
	next, c := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(Model)
	if c != nil {
		t.Fatalf("'!' should not return a cmd, got %v", c)
	}
	if !m.shellMode {
		t.Fatalf("expected shell mode after lone '!'")
	}
	if view := m.View(); !strings.Contains(view, "命令模式") {
		t.Fatalf("expected shell-mode indicator in view, got:\n%s", view)
	}

	// In shell mode a line runs as a shell command (no '!' prefix needed).
	m.composer.SetValue("echo wb-shell-mode-test")
	next, c = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(Model)
	if c == nil {
		t.Fatalf("expected shell command cmd in shell mode")
	}
	if len(m.items) == 0 || m.items[len(m.items)-1].Kind != itemShell {
		t.Fatalf("expected itemShell placeholder added")
	}
	msg := c()
	fm, ok := msg.(shellFinishedMsg)
	if !ok {
		t.Fatalf("expected shellFinishedMsg, got %T", msg)
	}
	next, _ = m.Update(fm)
	m = next.(Model)

	// Lone '!' exits shell mode.
	m.composer.SetValue("!")
	next, c = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(Model)
	if c != nil || m.shellMode {
		t.Fatalf("expected lone '!' to exit shell mode; shellMode=%v cmd=%v", m.shellMode, c)
	}

	// '!command' runs once without entering shell mode.
	m.composer.SetValue("!echo wb-inline-test")
	next, c = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(Model)
	if c == nil {
		t.Fatalf("expected cmd for '!command'")
	}
	if m.shellMode {
		t.Fatalf("'!command' should not enter shell mode")
	}
	if len(m.items) == 0 || m.items[len(m.items)-1].Kind != itemShell {
		t.Fatalf("expected itemShell placeholder added for '!command'")
	}
}
