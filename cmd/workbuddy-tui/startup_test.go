//go:build !windows

package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// TestStartupDoesNotProbeTerminalBackground is the regression test for the
// five-second blank screen at launch: bubbletea's package init calls
// lipgloss.HasDarkBackground(), which makes termenv emit an OSC 11 query
// ("ESC ] 11 ; ?") plus a cursor-position report and then block for
// termenv.OSCTimeout (5s) on terminals that never answer — Windows ConPTY,
// mosh, bare ptys, CI runners.
//
// The fix lives in internal/termfix (explicit background before bubbletea's
// init). This test reproduces the "no answer" terminal by running the built
// binary inside a pty from `script`, which forwards bytes but never replies to
// terminal queries, and asserts that:
//
//  1. no OSC 11 query is emitted at all, and
//  2. the first frame (alt-screen switch) arrives well under the 5s timeout.
func TestStartupDoesNotProbeTerminalBackground(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the CLI binary; skipped in -short mode")
	}
	scriptPath, err := exec.LookPath("script")
	if err != nil {
		t.Skip("`script` not available to allocate a pty")
	}

	bin := filepath.Join(t.TempDir(), "workbuddy-tui-test")
	build := exec.Command("go", "build", "-trimpath", "-o", bin, ".")
	build.Env = os.Environ()
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// `script -qec` allocates a pty, runs the command, and copies the raw bytes
	// to stdout. It never replies to OSC queries, exactly like ConPTY.
	cmd := exec.CommandContext(ctx, scriptPath, "-qec", bin, "/dev/null")
	cmd.Env = append(os.Environ(),
		"TERM=xterm-256color",
		"HOME="+t.TempDir(),
		"NO_COLOR=",
		"WB_OSC_QUERY=",
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	start := time.Now()
	if err := cmd.Start(); err != nil {
		t.Fatalf("start failed: %v", err)
	}
	defer func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_, _ = cmd.Process.Wait()
	}()

	// Poll for the alt-screen marker instead of waiting for the TUI to exit.
	deadline := start.Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if bytes.Contains(out.Bytes(), []byte("\x1b[?1049h")) {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	elapsed := time.Since(start)

	got := out.Bytes()
	if bytes.Contains(got, []byte("\x1b]11;?")) {
		t.Fatalf("startup emitted an OSC 11 background query; internal/termfix must set an explicit background before bubbletea's init")
	}
	if !bytes.Contains(got, []byte("\x1b[?1049h")) {
		t.Fatalf("TUI never reached its first frame within %s; output so far: %q", elapsed.Round(time.Millisecond), got)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("first frame took %s; expected well under the 5s OSC timeout", elapsed.Round(time.Millisecond))
	}
}
