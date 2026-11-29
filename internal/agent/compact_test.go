package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MobiusQAQ/wb-tui/internal/wb"
)

func TestCompactContextShortSession(t *testing.T) {
	sess := &wb.Session{
		ID:        "wb_test_short",
		Model:     "deepseek-v3-2-volc",
		Messages:  []wb.Message{{Role: "user", Content: "hello"}},
		CreatedAt: time.Now().UnixMilli(),
		UpdatedAt: time.Now().UnixMilli(),
	}
	_, err := CompactContext(context.Background(), sess, "", nil)
	if err == nil {
		t.Fatal("expected error for short session, got nil")
	}
}

func TestCompactContextSuccess(t *testing.T) {
	tempHome := t.TempDir()
	t.Setenv("HOME", tempHome)
	t.Setenv("USERPROFILE", tempHome)

	sessDir := filepath.Join(tempHome, ".workbuddy-cli", "sessions")
	if err := os.MkdirAll(sessDir, 0755); err != nil {
		t.Fatal(err)
	}

	sess := &wb.Session{
		ID:        "wb_test_compact",
		Model:     "deepseek-v3-2-volc",
		CreatedAt: time.Now().UnixMilli(),
		UpdatedAt: time.Now().UnixMilli(),
		Messages: []wb.Message{
			{Role: "system", Content: "Original system prompt"},
			{Role: "user", Content: "Turn 1: Please help analyze the repository architecture."},
			{Role: "assistant", Content: "I will check the files.", ToolCalls: []wb.ToolCall{{ID: "call_1", Function: wb.FunctionCall{Name: "list_dir", Arguments: `{"path":"."}`}}}},
			{Role: "tool", ToolCallID: "call_1", Content: "main.go\ngo.mod\nREADME.md\ninternal/"},
			{Role: "assistant", Content: "Turn 1 answer: Here is the architecture analysis..."},
			{Role: "user", Content: "Turn 2: Now inspect internal/agent/loop.go."},
			{Role: "assistant", Content: "Inspected. Loop is functioning properly."},
			{Role: "user", Content: "Turn 3: Latest query to keep alive."},
		},
	}

	res, err := CompactContext(context.Background(), sess, "", nil)
	if err != nil {
		t.Fatalf("CompactContext failed: %v", err)
	}

	if res.NewCount >= res.OldCount {
		t.Fatalf("expected message count to decrease: old %d, new %d", res.OldCount, res.NewCount)
	}
	if sess.Messages[0].Role != "system" {
		t.Fatalf("expected first message to be system, got %s", sess.Messages[0].Role)
	}
	// Verify last message is still Turn 3
	last := sess.Messages[len(sess.Messages)-1]
	if last.Content != "Turn 3: Latest query to keep alive." {
		t.Fatalf("expected last message to be preserved, got %v", last.Content)
	}

	// Verify session was saved to disk
	loaded, err := wb.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession failed: %v", err)
	}
	if len(loaded.Messages) != len(sess.Messages) {
		t.Fatalf("saved message count mismatch: %d vs %d", len(loaded.Messages), len(sess.Messages))
	}
}
