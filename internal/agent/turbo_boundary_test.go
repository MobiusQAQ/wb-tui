package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTurboBypassesWorkspaceBoundary verifies that the turbo policy can read,
// write and list paths outside the collected workspace roots, while every
// other policy still refuses them.
func TestTurboBypassesWorkspaceBoundary(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	ctx := context.Background()
	roots := CollectRoots(root, nil)

	outsideFile := filepath.Join(outside, "outside.txt")
	if err := os.WriteFile(outsideFile, []byte("OUTSIDE-CONTENT"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Non-turbo policies must still refuse the outside path.
	if got := ExecuteTool(ctx, roots, "read_file", ToolArgs{Path: outsideFile}, PolicyFullAuto); got.Err != nil || !strings.Contains(got.Output, "拒绝") {
		t.Fatalf("full-auto should refuse outside file, got: %+v", got)
	}

	// Turbo reads the outside file.
	read := ExecuteTool(ctx, roots, "read_file", ToolArgs{Path: outsideFile}, PolicyTurbo)
	if read.Err != nil || !strings.Contains(read.Output, "OUTSIDE-CONTENT") {
		t.Fatalf("turbo read_file outside failed: %+v", read)
	}

	// Turbo writes a new file outside the roots, including a nested dir.
	target := filepath.Join(outside, "nested", "written.txt")
	write := ExecuteTool(ctx, roots, "write_file", ToolArgs{Path: target, Content: "TURBO-WRITE"}, PolicyTurbo)
	if write.Err != nil {
		t.Fatalf("turbo write_file outside failed: %+v", write)
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "TURBO-WRITE" {
		t.Fatalf("outside file content = %q, err = %v", string(data), err)
	}

	// Turbo lists an outside directory.
	list := ExecuteTool(ctx, roots, "list_dir", ToolArgs{Path: outside}, PolicyTurbo)
	if list.Err != nil || !strings.Contains(list.Output, "outside.txt") {
		t.Fatalf("turbo list_dir outside failed: %+v", list)
	}
}

// TestResolvePathTurbo confirms ResolvePath only bypasses bounds for turbo.
func TestResolvePathTurbo(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "f.txt")

	if got := ResolvePath([]string{root}, outsideFile, PolicyTurbo); got == "" {
		t.Fatal("turbo ResolvePath returned empty for outside path")
	}
	if got := ResolvePath([]string{root}, outsideFile, PolicyFullAuto); got != "" {
		t.Fatalf("full-auto ResolvePath should be empty outside roots, got %q", got)
	}
	if got := ResolvePath([]string{root}, outsideFile, PolicyAsk); got != "" {
		t.Fatalf("ask ResolvePath should be empty outside roots, got %q", got)
	}
}
