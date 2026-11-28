package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
