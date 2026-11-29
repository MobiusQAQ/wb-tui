package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/MobiusQAQ/wb-tui/internal/agent"
	tea "github.com/charmbracelet/bubbletea"
)

// pumpAgent drains agent events until the turn finishes or deadline expires.
func pumpAgent(t *testing.T, m *Model, cmd tea.Cmd, timeout time.Duration) tea.Cmd {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cmd == nil {
			break
		}
		msg := cmd()
		if _, ok := msg.(agentEventMsg); !ok {
			if _, closed := msg.(agentClosedMsg); closed {
				next, _ := m.Update(msg)
				*m = next.(Model)
				cmd = nil
				break
			}
		}
		next, nextCmd := m.Update(msg)
		*m = next.(Model)
		cmd = nextCmd
		if !m.busy && m.queueFlushPending == false {
			break
		}
		if m.pendingPerm != nil {
			next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
			*m = next.(Model)
		}
	}
	return cmd
}

func TestQueueAndInsertWhileBusy(t *testing.T) {
	t.Setenv("WORKBUDDY_ACP_MOCK", "1")
	t.Setenv("WORKBUDDY_CLI_HOME", t.TempDir())
	InitColorProfile()

	root := t.TempDir()
	m := NewModel(Options{Cwd: root, Approval: agent.PolicyAsk, Mode: "default", Theme: "dark"})
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = next.(Model)

	// 1. Start a long-running turn.
	m.composer.SetValue("SLOW first turn")
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(Model)
	if !m.busy || cmd == nil {
		t.Fatalf("expected busy turn started")
	}

	// 2. Queue two messages while busy.
	for _, text := range []string{"queued-alpha", "queued-beta"} {
		m.composer.SetValue(text)
		next, c := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		m = next.(Model)
		if c != nil {
			t.Fatalf("queued message should not start a command, got %v", c)
		}
	}
	if len(m.queuedMessages) != 2 {
		t.Fatalf("expected 2 queued messages, got %d", len(m.queuedMessages))
	}
	if !m.busy {
		t.Fatalf("turn should still be busy after queueing")
	}

	// 3. Empty input + Enter => insert (cancel current, flush queue).
	m.composer.SetValue("")
	next, c := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(Model)
	if c != nil {
		t.Fatalf("insert should not return a cmd immediately, got %v", c)
	}
	if !m.queueFlushPending {
		t.Fatalf("expected queueFlushPending set after insert")
	}

	// 4. Pump events: old turn cancels, new queued turn starts and completes.
	cmd = pumpAgent(t, &m, cmd, 5*time.Second)
	cmd = pumpAgent(t, &m, cmd, 5*time.Second)

	if len(m.queuedMessages) != 0 {
		t.Fatalf("expected queue drained, got %d", len(m.queuedMessages))
	}
	if m.busy {
		t.Fatalf("expected final turn to finish")
	}
	view := m.View()
	if !strings.Contains(view, "queued-alpha") || !strings.Contains(view, "queued-beta") {
		t.Fatalf("expected queued text in transcript, got:\n%s", view)
	}
}

func TestQueueAccumulatesWithoutInsert(t *testing.T) {
	t.Setenv("WORKBUDDY_ACP_MOCK", "1")
	t.Setenv("WORKBUDDY_CLI_HOME", t.TempDir())
	InitColorProfile()

	root := t.TempDir()
	m := NewModel(Options{Cwd: root, Approval: agent.PolicyAsk, Mode: "default", Theme: "dark"})
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = next.(Model)

	m.composer.SetValue("SLOW block")
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(Model)

	// Non-empty input while busy always queues, even with queue present.
	m.composer.SetValue("msg one")
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(Model)
	m.composer.SetValue("msg two")
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(Model)
	if len(m.queuedMessages) != 2 {
		t.Fatalf("expected 2 queued, got %d", len(m.queuedMessages))
	}
	if m.queuedMessages[0].raw != "msg one" || m.queuedMessages[1].raw != "msg two" {
		t.Fatalf("queue order wrong: %+v", m.queuedMessages)
	}

	// Empty input with empty queue is a no-op.
	m.composer.SetValue("")
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(Model)
	if cmd != nil {
		t.Fatalf("empty submit with empty queue should be no-op")
	}
}
