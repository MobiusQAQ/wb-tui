package tui

import (
	"os"
	"path/filepath"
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

func TestResolveAttachments(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "foo.txt"), []byte("hello attach"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("SECRET=1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "pic.png"), []byte{0x89, 0x50, 0x4e, 0x47}, 0o644); err != nil {
		t.Fatal(err)
	}

	payload, notes, warns := ResolveAttachments("check @foo.txt and @.env", []string{"pic.png"}, []string{root}, true)
	parts, ok := payload.([]any)
	if !ok || len(parts) != 2 {
		t.Fatalf("expected multimodal text+image parts, got %#v", payload)
	}
	txtPart := parts[0].(map[string]any)["text"].(string)
	if !strings.Contains(txtPart, "hello attach") {
		t.Fatalf("expected foo.txt inlined, got %q", txtPart)
	}
	if strings.Contains(txtPart, "SECRET=1") {
		t.Fatalf("expected .env blocked from attachment")
	}
	if len(notes) != 2 || len(warns) != 1 {
		t.Fatalf("unexpected notes=%v warns=%v", notes, warns)
	}
}
