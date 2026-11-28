package tui

import (
	"strings"
	"testing"

	"github.com/mattn/go-runewidth"
)

func TestWrapTextCJK(t *testing.T) {
	text := "这是一个用于测试中文换行宽度的长句子ABC123"
	wrapped := WrapText(text, 12)
	for _, line := range strings.Split(wrapped, "\n") {
		if w := runewidth.StringWidth(line); w > 12 {
			t.Fatalf("line %q exceeded width 12 (got %d)", line, w)
		}
	}
}

func TestRenderMarkdownCodeBlock(t *testing.T) {
	InitColorProfile()
	th := BuildTheme("dark")
	md := "# 标题\n\n- 第一项 `code`\n\n```go\nfmt.Println(\"hi\")\n```"
	out := RenderMarkdown(md, 60, th)
	if !strings.Contains(out, "标题") || !strings.Contains(out, "go") || !strings.Contains(out, "Println") {
		t.Fatalf("unexpected markdown output:\n%s", out)
	}
}

func TestSlashAndFileMatching(t *testing.T) {
	cmds := MatchSlashCommands("/mo")
	if len(cmds) < 2 {
		t.Fatalf("expected /model and /mode matches, got %+v", cmds)
	}
	files := MatchWorkspaceFiles([]string{"cmd/main.go", "internal/wb/client.go", "README.md"}, "cli", 5)
	if len(files) != 1 || files[0] != "internal/wb/client.go" {
		t.Fatalf("unexpected file matches: %v", files)
	}
}
