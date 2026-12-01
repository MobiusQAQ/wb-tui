package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/MobiusQAQ/wb-tui/internal/wb"
)

func TestSplitPrevSummaryCarriesForward(t *testing.T) {
	msgs := []wb.Message{
		{Role: "user", Content: compactionSummaryPrefix + "\n## 进度\n- 已读 f01、f02"},
		{Role: "assistant", Content: "已完整理解上述历史上下文摘要，我将基于此背景继续协助工作。"},
		{Role: "user", Content: "继续处理 f03"},
		{Role: "tool", Content: "f03 内容"},
	}
	prev, rest := splitPrevSummary(msgs)
	if !strings.Contains(prev, "已读 f01、f02") {
		t.Fatalf("previous summary not captured: %q", prev)
	}
	if len(rest) != 3 {
		t.Fatalf("kept %d messages, want 3 (summary must be removed)", len(rest))
	}
	for _, m := range rest {
		if strings.Contains(wb.MessageText(m), compactionSummaryPrefix) {
			t.Fatal("summary must not be re-summarised")
		}
	}
}

func TestMergeSummariesKeepsOldContent(t *testing.T) {
	got := mergeSummaries("旧摘要：已读 f01", "新摘要：已读 f02")
	if !strings.Contains(got, "已读 f01") {
		t.Fatal("old summary must survive a second pass")
	}
	if !strings.Contains(got, "已读 f02") {
		t.Fatal("new summary must be appended")
	}
	if !strings.Contains(got, "不得丢弃") {
		t.Fatal("merge should state that the old content is preserved")
	}
}

func TestSplitPrevSummaryWithoutSummary(t *testing.T) {
	msgs := []wb.Message{{Role: "user", Content: "普通消息"}}
	prev, rest := splitPrevSummary(msgs)
	if prev != "" || len(rest) != 1 {
		t.Fatalf("no summary expected: prev=%q rest=%d", prev, len(rest))
	}
}

// A session that has barely started must not be summarised: the summary would say
// "nothing has been read yet", which is what made the model restart exploration.
func TestCompactContextSkipsThinMiddle(t *testing.T) {
	resetForTest(t)
	ResetLimits()
	MinCompactMiddleTokens = 6000

	sess := &wb.Session{
		ID:        "wb_thin_middle",
		Model:     "deepseek-v4.1-flash",
		CreatedAt: time.Now().UnixMilli(),
		UpdatedAt: time.Now().UnixMilli(),
	}
	sess.Messages = []wb.Message{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: "看一下目录"},
		{Role: "assistant", Content: "好", ToolCalls: []wb.ToolCall{{ID: "c1", Type: "function", Function: wb.FunctionCall{Name: "list_dir", Arguments: `{"path":"."}`}}}},
		{Role: "tool", ToolCallID: "c1", Content: "a.txt\nb.txt"},
		{Role: "user", Content: "再看一眼"},
		{Role: "assistant", Content: "好"},
		{Role: "user", Content: "继续"},
		{Role: "assistant", Content: "好"},
	}
	_, err := CompactContext(context.Background(), sess, "", nil)
	if err == nil || !strings.Contains(err.Error(), "历史内容过少") {
		t.Fatalf("thin middle should be skipped, got %v", err)
	}
}

// A short line that is long in bytes (CJK) must not panic the fallback summary.
func TestFallbackSummaryHandlesCJKShortLine(t *testing.T) {
	line := strings.Repeat("签", 27) // 81 bytes, 27 runes
	if len(line) <= 80 || len([]rune(line)) >= 80 {
		t.Fatalf("fixture must be >80 bytes but <80 runes: bytes=%d runes=%d", len(line), len([]rune(line)))
	}
	msgs := []wb.Message{{Role: "user", Content: line}}
	out := fallbackSummary(msgs) // must not panic
	if !strings.Contains(out, "签") {
		t.Fatalf("summary should keep the user's line, got %q", out)
	}

	// Long CJK line: truncated by runes, not bytes.
	long := []wb.Message{{Role: "user", Content: strings.Repeat("长", 200)}}
	got := fallbackSummary(long)
	if strings.ContainsRune(got, '\uFFFD') {
		t.Fatal("truncation must not split a multi-byte character")
	}
}

// A panic anywhere in the turn must surface as an error event, not kill the process.
func TestRunTurnRecoversPanic(t *testing.T) {
	resetForTest(t)
	ResetLimits()
	AutoCompactEnabled = false
	events := make(chan Event, 64)
	r := NewRunner(PolicyAsk)
	// nil session: the point is that a panic in the goroutine is caught.
	done := make(chan struct{})
	go func() {
		defer close(done)
		// Force a panic inside the recovered section by handing a nil session to a
		// path that dereferences it.
		r.RunTurn(context.Background(), nil, []string{"."}, events)
	}()
	<-done
	var sawError bool
	for ev := range events {
		if ev.Kind == EventTurnError {
			sawError = true
		}
	}
	if !sawError {
		t.Fatal("expected a TurnError event carrying the recovered panic")
	}
}
