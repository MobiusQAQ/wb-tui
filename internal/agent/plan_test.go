package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MobiusQAQ/wb-tui/internal/wb"
)

// runMockTurn drives one RunTurn against the built-in mock and returns the
// updated session.
func runMockTurn(t *testing.T, mode string, policy ApprovalPolicy, prompt string) (*wb.Session, string, []string) {
	t.Helper()
	t.Setenv("WORKBUDDY_ACP_MOCK", "1")
	t.Setenv("WORKBUDDY_CLI_HOME", t.TempDir())

	root := t.TempDir()
	sess := &wb.Session{
		ID:        "wb_test_plan_" + mode,
		Cwd:       root,
		Roots:     []string{root},
		Model:     wb.DefaultModel,
		Mode:      mode,
		CreatedAt: time.Now().UnixMilli(),
		UpdatedAt: time.Now().UnixMilli(),
		Messages:  []wb.Message{{Role: "user", Content: prompt}},
	}
	r := NewRunner(policy)
	events := make(chan Event, 256)
	go r.RunTurn(context.Background(), sess, []string{root}, events)

	var outputs []string
	for ev := range events {
		if ev.Kind == EventToolFinished {
			outputs = append(outputs, ev.Result.Output)
		}
		if ev.Kind == EventToolPermission {
			// Nothing should ever ask for approval in these cases; answer deny so
			// a regression surfaces as a blocked write rather than a hang.
			ev.Permission.Reply <- PermDeny
		}
	}
	return sess, root, outputs
}

func TestPlanModeBlocksMutatingTools(t *testing.T) {
	sess, root, outputs := runMockTurn(t, "plan", PolicyTurbo, "WRITE now")

	if _, err := os.Stat(filepath.Join(root, "mock-write.txt")); err == nil {
		t.Fatalf("plan mode executed write_file and created mock-write.txt")
	}
	blocked := false
	for _, o := range outputs {
		if strings.Contains(o, "Plan 模式") {
			blocked = true
		}
	}
	if !blocked {
		t.Fatalf("expected a plan-mode rejection in tool output, got %v", outputs)
	}
	_ = sess
}

func TestDefaultModeAllowsMutatingTools(t *testing.T) {
	_, root, _ := runMockTurn(t, "default", PolicyFullAuto, "WRITE now")

	if _, err := os.Stat(filepath.Join(root, "mock-write.txt")); err != nil {
		t.Fatalf("expected mock-write.txt in default mode: %v", err)
	}
}
