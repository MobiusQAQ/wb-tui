package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWorkspaceBoundaryAndTools(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("nope"), 0o644); err != nil {
		t.Fatal(err)
	}

	roots := CollectRoots(root, nil)
	if PathWithinRoots(roots, outsideFile) != "" {
		t.Fatalf("expected outside file to be rejected")
	}

	writeRes := ExecuteTool(context.Background(), roots, "write_file", ToolArgs{
		Path:    "sub/hello.txt",
		Content: "line1\nline2\n",
	})
	if writeRes.Err != nil {
		t.Fatalf("write_file failed: %v", writeRes.Err)
	}
	if writeRes.Diff == nil || !writeRes.Diff.IsNewFile || writeRes.Diff.Added != 2 {
		t.Fatalf("unexpected diff: %+v", writeRes.Diff)
	}

	readRes := ExecuteTool(context.Background(), roots, "read_file", ToolArgs{
		Path:      "sub/hello.txt",
		StartLine: 2,
		EndLine:   2,
	})
	if readRes.Err != nil || strings.TrimSpace(readRes.Output) != "line2" {
		t.Fatalf("unexpected read_file output: %+v", readRes)
	}

	listRes := ExecuteTool(context.Background(), roots, "list_dir", ToolArgs{Path: "."})
	if listRes.Err != nil || !strings.Contains(listRes.Output, "d sub") {
		t.Fatalf("unexpected list_dir output: %+v", listRes)
	}

	files := ListWorkspaceFiles(root, 50)
	if len(files) != 1 || files[0] != "sub/hello.txt" {
		t.Fatalf("unexpected workspace files: %v", files)
	}
}

func TestBuildDiffSummaryModify(t *testing.T) {
	d := BuildDiffSummary("a\nb\nc\n", "a\nx\nc\nd\n", true, 20)
	if d.IsNewFile || d.Added != 2 || d.Removed != 1 {
		t.Fatalf("unexpected diff summary: %+v", d)
	}
}

func TestSensitivePathAndUndoAndExtraSystem(t *testing.T) {
	root := t.TempDir()
	roots := CollectRoots(root, nil)

	if blocked, _ := IsSensitivePath(filepath.Join(root, ".workbuddy-cli", "auth.json")); !blocked {
		t.Fatalf("expected auth.json to be blocked")
	}
	if blocked, _ := IsSensitivePath(filepath.Join(root, ".ssh", "id_ed25519")); !blocked {
		t.Fatalf("expected .ssh key to be blocked")
	}
	if blocked, _ := IsSensitivePath(filepath.Join(root, ".env")); !blocked {
		t.Fatalf("expected .env to be blocked")
	}
	if blocked, _ := IsSensitivePath(filepath.Join(root, ".env.example")); blocked {
		t.Fatalf("expected .env.example to be allowed")
	}

	// Test read_file rejects .env
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("SECRET=123"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := ExecuteTool(context.Background(), roots, "read_file", ToolArgs{Path: ".env"})
	if res.Err == nil {
		t.Fatalf("expected read_file .env to fail")
	}

	// Test write_file snapshot + UndoLastEdit
	r := NewRunner(PolicyFullAuto)
	w1 := ExecuteTool(context.Background(), roots, "write_file", ToolArgs{Path: "note.txt", Content: "v1"})
	r.RecordSnapshot(w1.Snapshot)
	w2 := ExecuteTool(context.Background(), roots, "write_file", ToolArgs{Path: "note.txt", Content: "v2"})
	r.RecordSnapshot(w2.Snapshot)

	if _, err := r.UndoLastEdit(); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(root, "note.txt"))
	if string(got) != "v1" {
		t.Fatalf("expected rollback to v1, got %q", string(got))
	}
	if _, err := r.UndoLastEdit(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "note.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected note.txt removed on second undo")
	}

	// Test untruncated ExtraSystemPrompt (> 6000 chars)
	longPrompt := strings.Repeat("A", 6500)
	sysFile := filepath.Join(root, "custom-sys.md")
	if err := os.WriteFile(sysFile, []byte(longPrompt), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WORKBUDDY_TUI_SYSTEM", sysFile)
	loaded := ExtraSystemPrompt("")
	if len(loaded) != 6500 {
		t.Fatalf("expected full 6500-char prompt without truncation, got %d", len(loaded))
	}
}

func TestTimeoutMessageReflectsConfiguredTimeout(t *testing.T) {
	resetForTest(t)
	old := CmdTimeout
	t.Cleanup(func() { CmdTimeout = old })
	CmdTimeout = 200 * time.Millisecond
	res := execBash(context.Background(), []string{t.TempDir()}, "sleep 5")
	if !strings.Contains(res.Output, "timed out after 200ms") {
		t.Fatalf("timeout message should reflect CmdTimeout, got: %q", res.Output)
	}
	if strings.Contains(res.Output, "60s") {
		t.Fatalf("stale hardcoded 60s leaked into message: %q", res.Output)
	}
}
