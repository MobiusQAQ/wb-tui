package agent

import (
	"fmt"
	"strings"
	"testing"

	"github.com/MobiusQAQ/wb-tui/internal/wb"
)

// buildLongSession mirrors the shape that used to blow the window: many
// assistant/tool exchange pairs where every tool result is near the 8k cap.
func buildLongSession(pairs int) []wb.Message {
	msgs := []wb.Message{{Role: "system", Content: "sys prompt"}}
	for i := 0; i < pairs; i++ {
		id := fmt.Sprintf("call_%03d", i)
		msgs = append(msgs,
			wb.Message{Role: "user", Content: fmt.Sprintf("step %d", i)},
			wb.Message{
				Role: "assistant",
				ToolCalls: []wb.ToolCall{{
					ID:       id,
					Type:     "function",
					Function: wb.FunctionCall{Name: "bash", Arguments: `{"command":"ls"}`},
				}},
				Reasoning: strings.Repeat("think", 100),
			},
			wb.Message{Role: "tool", ToolCallID: id, Content: strings.Repeat("x", 8000)},
		)
	}
	return msgs
}

func TestWindowMessagesRespectsTokenBudget(t *testing.T) {
	resetForTest(t)
	ResetLimits()
	ContextBudgetTokens = 6000

	full := buildLongSession(30)
	before := wb.EstimateMessagesTokens(full)
	out := windowMessages(full)
	after := wb.EstimateMessagesTokens(out)

	if before < 40000 {
		t.Fatalf("test fixture too small: %d tokens", before)
	}
	if after > ContextBudgetTokens {
		t.Fatalf("budget exceeded: %d > %d", after, ContextBudgetTokens)
	}
	if out[0].Role != "system" {
		t.Fatalf("system message must stay first, got %q", out[0].Role)
	}
	// The tail of the conversation (the current step) must survive verbatim.
	lastFull := wb.MessageText(full[len(full)-1])
	lastOut := wb.MessageText(out[len(out)-1])
	if lastFull != lastOut {
		t.Fatalf("tail message was mutated:\nwant %.60q\ngot  %.60q", lastFull, lastOut)
	}
}

func TestWindowMessagesKeepsToolPairing(t *testing.T) {
	resetForTest(t)
	ResetLimits()
	ContextBudgetTokens = 6000

	out := windowMessages(buildLongSession(30))

	if out[1].Role == "tool" {
		t.Fatal("window must not start with an orphan tool message")
	}
	// Every tool message must answer a tool call that is still in the window.
	pending := map[string]bool{}
	for _, m := range out {
		if m.Role == "assistant" {
			for _, tc := range m.ToolCalls {
				pending[tc.ID] = true
			}
		}
		if m.Role == "tool" {
			if !pending[m.ToolCallID] {
				t.Fatalf("orphan tool message %q", m.ToolCallID)
			}
			delete(pending, m.ToolCallID)
		}
	}
	if len(pending) != 0 {
		t.Fatalf("assistant tool calls left unanswered: %v", pending)
	}
}

func TestWindowMessagesElidesBeforeDropping(t *testing.T) {
	resetForTest(t)
	ResetLimits()
	// Large enough that stage-1 elision alone should be able to fit the window,
	// so no message get dropped.
	ContextBudgetTokens = 12000

	full := buildLongSession(12)
	out := windowMessages(full)

	if len(out) != len(full) {
		t.Fatalf("elision should have sufficed: kept %d of %d messages", len(out), len(full))
	}
	elided := 0
	for _, m := range out {
		if strings.Contains(wb.MessageText(m), "已省略") {
			elided++
		}
	}
	if elided == 0 {
		t.Fatal("expected some old tool output to be elided")
	}
	// Elided output must tell the model what happened, not silently truncate.
	marked := false
	for _, m := range out {
		if m.Role == "tool" && strings.Contains(wb.MessageText(m), "如需完整内容请重新读取") {
			marked = true
			break
		}
	}
	if !marked {
		t.Fatal("no tool message carries the elision marker")
	}
}

func TestWindowMessagesBudgetDisabledKeepsOldBehaviour(t *testing.T) {
	resetForTest(t)
	ResetLimits()
	ContextBudgetTokens = 0
	ContextWindowMsgs = 80

	out := windowMessages(buildLongSession(10))
	if len(out) != 31 {
		t.Fatalf("with budget disabled all 1+30 messages should survive, got %d", len(out))
	}
}

func TestElideToolOutputKeepsHead(t *testing.T) {
	got := elideToolOutput(strings.Repeat("a", elidedToolOutputRunes+500))
	if !strings.HasPrefix(got, strings.Repeat("a", 50)) {
		t.Fatal("head of the tool output must be preserved")
	}
	if !strings.Contains(got, "已省略 500 字符") {
		t.Fatalf("missing elision count: %.80q", got[len(got)-80:])
	}
}

func TestShouldAutoCompact(t *testing.T) {
	resetForTest(t)
	ResetLimits()
	// Exercise the absolute fallback; window-relative thresholds have their own test.
	ModelWindowTokens = 0

	short := &wb.Session{Messages: []wb.Message{{Role: "user", Content: "hi"}}}
	if shouldAutoCompact(short) {
		t.Fatal("a two-message session must not trigger compaction")
	}

	big := &wb.Session{}
	for i := 0; i < 40; i++ {
		big.Messages = append(big.Messages,
			wb.Message{Role: "user", Content: "step"},
			wb.Message{Role: "assistant", Content: strings.Repeat("x", 4000)},
		)
	}
	AutoCompactThresholdTokens = 40000
	if !shouldAutoCompact(big) {
		t.Fatal("a session past the threshold should compact")
	}

	AutoCompactThresholdTokens = 0
	if shouldAutoCompact(big) {
		t.Fatal("threshold 0 disables compaction")
	}

	AutoCompactThresholdTokens = 40000
	AutoCompactEnabled = false
	if shouldAutoCompact(big) {
		t.Fatal("AutoCompactEnabled=false must disable compaction")
	}
}

func TestShouldRecompactGuardsAgainstThrash(t *testing.T) {
	if !shouldRecompact(50000, 0) {
		t.Fatal("first compaction must always be allowed")
	}
	// just after compacting to 24000, the transcript at 26000 must not re-compact
	if shouldRecompact(26000, 24000) {
		t.Fatal("re-compacting after a tiny regrowth is thrash")
	}
	// 25% regrowth is the threshold
	if !shouldRecompact(30000, 24000) {
		t.Fatal("enough regrowth should allow another pass")
	}
	if shouldRecompact(29900, 24000) {
		t.Fatal("below the regrowth threshold must be refused")
	}
}

func TestCompactThresholdScalesWithWindow(t *testing.T) {
	resetForTest(t)
	ResetLimits()

	// 1M window: 0.3 / 0.7 both exceed the 200k per-call cap.
	ModelWindowTokens = 1000000
	if got := CompactThresholdPre(); got != DefaultCompactTokenCap {
		t.Fatalf("pre threshold = %d, want cap %d", got, DefaultCompactTokenCap)
	}
	if got := CompactThresholdMid(); got != DefaultCompactTokenCap {
		t.Fatalf("mid threshold = %d, want cap %d", got, DefaultCompactTokenCap)
	}

	// small window: ratios apply directly, floored at 2x the request budget
	ModelWindowTokens = 96000
	ContextBudgetTokens = 24000
	// 0.3 x 96k = 28.8k, raised by the 2x-budget floor to 48k
	if got := CompactThresholdPre(); got != 48000 {
		t.Fatalf("96k window pre = %d, want 48000 (2x budget floor)", got)
	}
	if got := CompactThresholdMid(); got != 67200 {
		t.Fatalf("96k window mid = %d, want 67200", got)
	}

	// window so small that 0.3 falls under 2x budget: the floor wins
	ModelWindowTokens = 64000
	if got := CompactThresholdPre(); got != 48000 {
		t.Fatalf("floor should raise 19200 to 48000, got %d", got)
	}

	// unknown window falls back to the legacy absolute threshold
	ModelWindowTokens = 0
	AutoCompactThresholdTokens = 40000
	if got := CompactThresholdPre(); got != 40000 {
		t.Fatalf("fallback = %d, want 40000", got)
	}
}

func TestCompactThresholdRespectsCap(t *testing.T) {
	resetForTest(t)
	ResetLimits()
	ModelWindowTokens = 1000000
	CompactTokenCap = 90000
	if got := CompactThresholdPre(); got != 90000 {
		t.Fatalf("cap = %d, want 90000", got)
	}
}

func TestBudgetModeRaisesMessageWindow(t *testing.T) {
	resetForTest(t)
	ResetLimits()

	// 200 short exchanges: 400 non-system messages.
	var msgs []wb.Message
	for i := 0; i < 200; i++ {
		msgs = append(msgs,
			wb.Message{Role: "user", Content: "u"},
			wb.Message{Role: "assistant", Content: "a"},
		)
	}

	// Budget off: legacy 80-message window.
	ContextBudgetTokens = 0
	ContextWindowMsgs = 80
	if got := len(windowMessages(msgs)); got != 80 {
		t.Fatalf("budget off kept %d messages, want 80 (legacy window)", got)
	}

	// Budget on: the count floor is 150, so the budget becomes the binding gate.
	ContextBudgetTokens = 24000
	if got := len(windowMessages(msgs)); got != 150 {
		t.Fatalf("budget mode kept %d messages, want 150 (budgeted floor)", got)
	}

	// An explicit larger window still wins.
	ContextWindowMsgs = 400
	if got := len(windowMessages(msgs)); got != 400 {
		t.Fatalf("explicit window kept %d, want 400", got)
	}
	ContextWindowMsgs = 80

	// And the budget still trims the raised window down to its own size.
	big := buildLongSession(30) // 8k tool results
	out := windowMessages(big)
	if got := wb.EstimateMessagesTokens(out); got > ContextBudgetTokens {
		t.Fatalf("budget not enforced after raising the window: %d > %d", got, ContextBudgetTokens)
	}
}
