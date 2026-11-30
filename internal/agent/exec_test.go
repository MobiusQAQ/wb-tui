package agent

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A command that leaves a background child holding the output pipe used to keep
// cmd.Wait() blocked long after CmdTimeout: `sleep 3; echo hi` froze the whole
// turn (no EventToolFinished, Esc had no effect).
func TestBashWithBackgroundChildDoesNotHang(t *testing.T) {
	resetForTest(t)
	old := CmdTimeout
	t.Cleanup(func() { CmdTimeout = old })
	CmdTimeout = 300 * time.Millisecond

	start := time.Now()
	res := execBash(context.Background(), []string{t.TempDir()}, "sleep 3; echo hi")
	elapsed := time.Since(start)

	if elapsed > 3*time.Second {
		t.Fatalf("execBash blocked for %s with CmdTimeout=300ms; background child kept the pipe open", elapsed)
	}
	if !strings.Contains(res.Output, "timed out after 300ms") {
		t.Fatalf("expected timeout marker, got %q", res.Output)
	}
}

// Cancelling or timing out must reap the whole process group, not just bash.
func TestBashTimeoutKillsGrandchildren(t *testing.T) {
	if _, err := os.Stat("/proc"); err != nil {
		t.Skip("/proc not available")
	}
	resetForTest(t)
	old := CmdTimeout
	t.Cleanup(func() { CmdTimeout = old })
	CmdTimeout = 300 * time.Millisecond

	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	// The pipeline keeps a grandchild alive; bash stays the direct child.
	cmd := "sleep 20 | cat > /dev/null & echo $! > " + pidFile + "; sleep 20"
	_ = execBash(context.Background(), []string{dir}, cmd)

	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Skipf("child pid file missing, cannot verify: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Skipf("unparsable pid %q: %v", raw, err)
	}
	// Give the kernel a moment to reap the group.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join("/proc", strconv.Itoa(pid))); err != nil {
			return // grandchild is gone
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("grandchild pid %d survived the timeout kill", pid)
}

// A dangling symlink inside the workspace must not become a write outside it.
func TestDanglingSymlinkCannotEscapeWorkspace(t *testing.T) {
	root := t.TempDir()
	outsideDir := t.TempDir()
	outsideTarget := filepath.Join(outsideDir, "escaped.txt")

	link := filepath.Join(root, "pwn")
	if err := os.Symlink(outsideTarget, link); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}

	if got := ResolvePath([]string{root}, "pwn", PolicyAsk); got != "" {
		t.Fatalf("ResolvePath accepted a dangling symlink: %q", got)
	}
	res := ExecuteTool(context.Background(), []string{root}, "write_file", ToolArgs{
		Path:    "pwn",
		Content: "ESCAPED",
	}, PolicyFullAuto)
	if res.Err == nil && !strings.Contains(res.Output, "拒绝") {
		t.Fatalf("write_file via dangling symlink was not rejected: %+v", res)
	}
	if _, err := os.Stat(outsideTarget); err == nil {
		t.Fatalf("write_file created %s outside the workspace", outsideTarget)
	}
}

// Arguments that are not valid JSON must fail loudly instead of degrading into
// an empty command that reports exit 0.
func TestInvalidToolArgumentsAreRejected(t *testing.T) {
	subset := ParseToolArgs(`{"commnd":"rm -rf build"`)
	if subset.ParseErr == nil {
		t.Fatal("expected ParseErr for truncated JSON")
	}
	res := ExecuteTool(context.Background(), []string{t.TempDir()}, "bash", subset, PolicyFullAuto)
	if res.Err == nil {
		t.Fatalf("expected error, got %+v", res)
	}
	if !strings.Contains(res.Output, "合法 JSON") {
		t.Fatalf("unexpected message: %q", res.Output)
	}
}
