package agent

import (
	"os"
	"strings"
	"testing"

	"github.com/MobiusQAQ/wb-tui/internal/wb"
)

func TestCapToolOutputSpillsToDisk(t *testing.T) {
	resetForTest(t)
	ResetLimits()
	t.Setenv("WORKBUDDY_CLI_HOME", t.TempDir())

	big := strings.Repeat("行内容\n", 4000) // ~16000 runes
	out := capToolOutput("bash", big)

	if !strings.Contains(out, "输出已截断") {
		t.Fatalf("missing truncation note: %.80q", out)
	}
	if !strings.Contains(out, "read_file") {
		t.Fatal("note should tell the model how to get the rest")
	}
	// head + tail are bounded by the cap (plus the markers)
	if got := len([]rune(out)); got > DefaultMaxToolOutputRunes+300 {
		t.Fatalf("capped output = %d runes, want <= %d", got, DefaultMaxToolOutputRunes+300)
	}
	// the spilled file must exist and hold the full text
	path := ""
	for _, line := range strings.Split(out, "\n") {
		if i := strings.Index(line, "保存到 "); i >= 0 {
			path = strings.TrimRight(line[i+len("保存到 "):], "）)]")
			path = strings.SplitN(path, "（", 2)[0]
		}
	}
	if path == "" {
		t.Fatal("spill path not reported")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("spilled file unreadable: %v", err)
	}
	if string(data) != big {
		t.Fatal("spilled file must contain the full output")
	}
}

func TestCapToolOutputSmallPassesThrough(t *testing.T) {
	resetForTest(t)
	ResetLimits()
	in := strings.Repeat("a", DefaultMaxToolOutputRunes)
	if got := capToolOutput("bash", in); got != in {
		t.Fatal("output within the cap must not be touched")
	}
}

func TestElideOldToolArgsShrinksOnlyLargeArgs(t *testing.T) {
	small := wb.Message{
		Role: "assistant",
		ToolCalls: []wb.ToolCall{{
			ID: "c1", Type: "function",
			Function: wb.FunctionCall{Name: "bash", Arguments: `{"command":"ls"}`},
		}},
	}
	big := wb.Message{
		Role: "assistant",
		ToolCalls: []wb.ToolCall{{
			ID: "c2", Type: "function",
			Function: wb.FunctionCall{Name: "bash", Arguments: `{"command":"` + strings.Repeat("x", 3000) + `"}`},
		}},
	}

	origBigArgs := big.ToolCalls[0].Function.Arguments
	elideOldToolArgs(&small)
	elideOldToolArgs(&big)

	if small.ToolCalls[0].Function.Arguments != `{"command":"ls"}` {
		t.Fatal("small arguments must be kept verbatim")
	}
	if got := big.ToolCalls[0].Function.Arguments; !strings.Contains(got, "_elided") {
		t.Fatalf("large arguments should be elided, got %.40q", got)
	}
	if big.ToolCalls[0].Function.Name != "bash" || big.ToolCalls[0].ID != "c2" {
		t.Fatal("call identity must survive elision")
	}
	if origBigArgs == big.ToolCalls[0].Function.Arguments {
		t.Fatal("test fixture did not actually shrink")
	}
}

func TestWindowBudgetHandlesLargeToolArgs(t *testing.T) {
	resetForTest(t)
	ResetLimits()
	ContextBudgetTokens = 8000

	msgs := []wb.Message{{Role: "system", Content: "sys"}}
	for i := 0; i < 12; i++ {
		id := "call_" + string(rune('a'+i))
		msgs = append(msgs,
			wb.Message{Role: "user", Content: "go"},
			wb.Message{Role: "assistant", ToolCalls: []wb.ToolCall{{
				ID: id, Type: "function",
				Function: wb.FunctionCall{Name: "bash", Arguments: `{"command":"` + strings.Repeat("s", 2500) + `"}`},
			}}},
			wb.Message{Role: "tool", ToolCallID: id, Content: strings.Repeat("y", 3000)},
		)
	}
	out := windowMessages(msgs)
	if got := wb.EstimateMessagesTokens(out); got > ContextBudgetTokens {
		t.Fatalf("budget exceeded with large tool args: %d > %d", got, ContextBudgetTokens)
	}
	for _, m := range out {
		for _, tc := range m.ToolCalls {
			if len([]rune(tc.Function.Arguments)) > 4000 {
				t.Fatalf("oversized arguments survived the budget pass: %d runes",
					len([]rune(tc.Function.Arguments)))
			}
		}
	}
}

func TestCapToolOutputKeepsTail(t *testing.T) {
	resetForTest(t)
	ResetLimits()
	t.Setenv("WORKBUDDY_CLI_HOME", t.TempDir())

	var sb strings.Builder
	sb.WriteString("HEAD-MARKER\n")
	sb.WriteString(strings.Repeat("填充行内容\n", 1200))
	sb.WriteString("TAIL-MARKER exit 3\n")
	out := capToolOutput("bash", sb.String())

	if !strings.Contains(out, "HEAD-MARKER") {
		t.Fatal("head must be kept")
	}
	if !strings.Contains(out, "TAIL-MARKER") {
		t.Fatal("tail must be kept: errors and exit codes live there")
	}
	if !strings.Contains(out, "中间略去") {
		t.Fatal("elision marker missing")
	}
	if len([]rune(out)) > DefaultMaxToolOutputRunes+200 {
		t.Fatalf("output too large: %d runes", len([]rune(out)))
	}
}

func TestRepeatedReadIsCachedUntilMutation(t *testing.T) {
	resetForTest(t)
	ResetLimits()
	r := NewRunner(PolicyAsk)
	r.resetTurnTracking()

	r.noteCall("read_file", `{"path":"a.txt"}`, "AAA")
	if got, ok := r.cachedRead("read_file", `{"path":"a.txt"}`); !ok || got != "AAA" {
		t.Fatalf("identical read should be cached, got %q ok=%v", got, ok)
	}

	// A mutation invalidates the cache: the file may have changed.
	r.noteCall("bash", `{"command":"echo x > a.txt"}`, "ok")
	if _, ok := r.cachedRead("read_file", `{"path":"a.txt"}`); ok {
		t.Fatal("cache must be dropped after a mutating call")
	}

	// bash results are never cached, no matter how often they repeat.
	r.noteCall("bash", `{"command":"ls"}`, "x")
	if _, ok := r.cachedRead("bash", `{"command":"ls"}`); ok {
		t.Fatal("bash must never be served from cache")
	}
}

func TestDecorateRepeatWarnsOnVerbatimRepeats(t *testing.T) {
	resetForTest(t)
	ResetLimits()
	r := NewRunner(PolicyAsk)
	r.resetTurnTracking()
	args := `{"command":"unzip -o x.zip"}`

	r.noteCall("bash", args, "first")
	first := r.decorateRepeat("bash", args, "second")
	if strings.Contains(first, "完全相同") {
		t.Fatal("the first repeat should stay clean")
	}
	r.noteCall("bash", args, "second")
	second := r.decorateRepeat("bash", args, "third")
	if !strings.Contains(second, "完全相同") {
		t.Fatal("a verbatim repeat must be called out")
	}
	if !strings.Contains(second, "third") {
		t.Fatal("warning must not swallow the actual output")
	}
}
