package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MobiusQAQ/wb-tui/internal/wb"
)

// assertNoOrphanToolMessages fails when a tool result lost the assistant that
// issued its tool_calls (servers reject such a sequence with 400).
func assertNoOrphanToolMessages(t *testing.T, msgs []wb.Message) {
	t.Helper()
	for i, m := range msgs {
		if m.Role != "tool" {
			continue
		}
		j := i - 1
		for j >= 0 && msgs[j].Role == "tool" {
			j--
		}
		if j < 0 || msgs[j].Role != "assistant" || len(msgs[j].ToolCalls) == 0 {
			t.Fatalf("orphan tool message at index %d: %+v", i, msgs)
		}
	}
}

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
	// 这里的消息是精简夹具；下限另有 TestCompactContextSkipsThinMiddle 覆盖。
	MinCompactMiddleTokens = 0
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

// When the only thing left to summarise is the question in front of a trailing
// tool-call group, the old boundary gave up and clamped onto the last message,
// which left a lone `tool` message with no assistant (OpenAI-compatible servers
// reject that). Refusing and leaving the session untouched is the safe outcome.
func TestCompactContextRefusesWhenOnlyToolGroupRemains(t *testing.T) {
	tempHome := t.TempDir()
	t.Setenv("HOME", tempHome)
	t.Setenv("USERPROFILE", tempHome)
	t.Setenv("WORKBUDDY_CLI_HOME", filepath.Join(tempHome, ".workbuddy-cli"))

	sess := &wb.Session{
		ID:        "wb_test_toolgroup",
		Model:     "deepseek-v3-2-volc",
		CreatedAt: time.Now().UnixMilli(),
		UpdatedAt: time.Now().UnixMilli(),
		Messages: []wb.Message{
			{Role: "system", Content: "sys"},
			{Role: "user", Content: "question"},
			{Role: "assistant", ToolCalls: []wb.ToolCall{{ID: "c1", Function: wb.FunctionCall{Name: "list_dir", Arguments: "{}"}}}},
			{Role: "tool", ToolCallID: "c1", Content: "one"},
			{Role: "tool", ToolCallID: "c1", Content: "two"},
			{Role: "tool", ToolCallID: "c1", Content: "three"},
		},
	}
	before := len(sess.Messages)

	res, err := CompactContext(context.Background(), sess, "", nil)
	if err == nil {
		// If a future boundary choice compacts this session, it must not orphan a
		// tool message (the regression this test guards).
		assertNoOrphanToolMessages(t, sess.Messages)
		if res.NewCount >= res.OldCount {
			t.Fatalf("compaction did not reduce messages: %d -> %d", res.OldCount, res.NewCount)
		}
	}
	if len(sess.Messages) != before && err != nil {
		t.Fatalf("refused compaction still modified the session: %d -> %d messages", before, len(sess.Messages))
	}
}

// A compacted session must never contain a tool message that lost its assistant.
func TestCompactContextDoesNotOrphanToolMessages(t *testing.T) {
	MinCompactMiddleTokens = 0
	tempHome := t.TempDir()
	t.Setenv("HOME", tempHome)
	t.Setenv("USERPROFILE", tempHome)
	t.Setenv("WORKBUDDY_CLI_HOME", filepath.Join(tempHome, ".workbuddy-cli"))

	sess := &wb.Session{
		ID:        "wb_test_toolgroup_ok",
		Model:     "deepseek-v3-2-volc",
		CreatedAt: time.Now().UnixMilli(),
		UpdatedAt: time.Now().UnixMilli(),
		Messages: []wb.Message{
			{Role: "system", Content: "sys"},
			{Role: "user", Content: "q1"},
			{Role: "assistant", Content: "reading", ToolCalls: []wb.ToolCall{{ID: "c1", Function: wb.FunctionCall{Name: "list_dir", Arguments: "{}"}}}},
			{Role: "tool", ToolCallID: "c1", Content: "one"},
			{Role: "assistant", Content: "a1"},
			{Role: "user", Content: "q2"},
			{Role: "assistant", Content: "a2"},
			{Role: "user", Content: "q3"},
			{Role: "assistant", Content: "a3"},
		},
	}

	if _, err := CompactContext(context.Background(), sess, "", nil); err != nil {
		t.Fatalf("CompactContext failed: %v", err)
	}
	assertNoOrphanToolMessages(t, sess.Messages)
}
