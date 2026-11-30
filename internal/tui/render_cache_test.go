package tui

import (
	"strings"
	"testing"

	"github.com/MobiusQAQ/wb-tui/internal/agent"
	"github.com/MobiusQAQ/wb-tui/internal/wb"
)

func newTestModel(items int) *Model {
	m := &Model{}
	m.theme = BuildTheme("dark")
	m.width = 120
	m.height = 40
	m.ready = true
	m.session = &wb.Session{ID: "wb_test", Model: "deepseek-v4-flash", Mode: "default"}
	m.runner = agent.NewRunner(agent.PolicyAsk)
	m.wsInfo = agent.WorkspaceInfo{Root: `C:\work`, Name: "work"}
	for i := 0; i < items; i++ {
		m.items = append(m.items,
			transcriptItem{Kind: itemUser, Text: "问题 " + strings.Repeat("长内容的用户输入 ", 8)},
			transcriptItem{Kind: itemAssistant, Text: "回答 " + strings.Repeat("正文内容 ", 40)},
			transcriptItem{Kind: itemTool, ToolName: "bash", Title: "bash: ls", Status: toolDone, Preview: "exit 0"},
		)
	}
	return m
}

// The cached prefix must never change what the user sees.
func TestRenderCacheMatchesUncachedRender(t *testing.T) {
	cached := newTestModel(8)
	first := cached.renderTranscript()

	plain := newTestModel(8)
	plain.invalidateRender() // force a full rebuild each time
	second := plain.renderTranscript()

	if first != second {
		t.Fatal("cached render differs from a full render on the same transcript")
	}
}

func TestRenderCacheReusesPrefix(t *testing.T) {
	m := newTestModel(10)
	m.renderTranscript()
	if got, want := m.tcache.n, len(m.items)-1; got != want {
		t.Fatalf("cached prefix = %d items, want %d (the whole transcript minus the tail)", got, want)
	}

	// Streaming grows the tail only: the prefix must stay cached.
	m.items[len(m.items)-1].Text += "追加"
	before := m.tcache.n
	m.renderTranscript()
	if m.tcache.n != before {
		t.Fatal("appending to the tail should not invalidate the prefix")
	}
}

func TestRenderCacheInvalidatesOnOlderItemMutation(t *testing.T) {
	m := newTestModel(6)
	before := m.renderTranscript()

	// A tool result landing on an older item is exactly what used to need a full
	// re-render; the epoch bump must make the new output show up.
	m.items[2].Status = toolFailed
	m.items[2].Preview = "exit 1"
	m.invalidateRender()
	after := m.renderTranscript()

	if before == after {
		t.Fatal("mutating an older item must change the rendered output")
	}
	if m.tcache.n != len(m.items)-1 {
		t.Fatalf("cache should be warm again after invalidation, n=%d", m.tcache.n)
	}
}

func TestRenderCacheRespectsWidthAndFlags(t *testing.T) {
	m := newTestModel(4)
	m.renderTranscript()

	m.width = 80
	m.renderTranscript()
	if m.tcache.width != 78 {
		t.Fatalf("cache width = %d, want 78", m.tcache.width)
	}

	m.showThinking = true
	m.renderTranscript()
	if !m.tcache.showThinking {
		t.Fatal("cache must track showThinking")
	}

	plain := newTestModel(4)
	plain.width = 80
	plain.showThinking = true
	if m.renderTranscript() != plain.renderTranscript() {
		t.Fatal("cached render with new flags differs from a full render")
	}
}

func TestRenderCacheSkipsRunningTool(t *testing.T) {
	m := newTestModel(3)
	// items are [user, assistant, tool] triples: index 5 is the second tool card.
	if m.items[5].Kind != itemTool {
		t.Fatalf("fixture layout changed: item[5] is %v", m.items[5].Kind)
	}
	m.items[5].Status = toolRunning // inside what would otherwise be the cached prefix
	m.renderTranscript()
	if m.tcache.n > 5 {
		t.Fatalf("running tool at index 5 must stop the cache, got n=%d", m.tcache.n)
	}
}
