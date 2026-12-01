package agent

import (
	"strings"
	"testing"
)

func TestAdvanceIdle(t *testing.T) {
	idle := 0
	for i := 0; i < 3; i++ {
		idle = advanceIdle(idle, false)
	}
	if idle != 3 {
		t.Fatalf("idle = %d, want 3", idle)
	}
	if idle = advanceIdle(idle, true); idle != 0 {
		t.Fatalf("a write must reset the counter, got %d", idle)
	}
}

func TestExplorationNoteThresholds(t *testing.T) {
	resetForTest(t)
	ResetLimits()
	ExploreWarnRounds = 8
	ExploreHardRounds = 16

	if got := explorationNote(7, "default"); got != "" {
		t.Fatalf("below the warn threshold must stay silent, got %q", got)
	}
	// soft reminder repeats every 4 rounds
	if got := explorationNote(8, "default"); !strings.Contains(got, "没有任何写操作") {
		t.Fatalf("8 rounds should warn, got %q", got)
	}
	if got := explorationNote(9, "default"); got != "" {
		t.Fatalf("9 rounds should not repeat, got %q", got)
	}
	if got := explorationNote(12, "default"); !strings.Contains(got, "没有任何写操作") {
		t.Fatalf("12 rounds should warn again, got %q", got)
	}
	// hard stop
	if got := explorationNote(16, "default"); !strings.Contains(got, "必须二选一") {
		t.Fatalf("16 rounds should demand a decision, got %q", got)
	}
	// plan mode never writes, so it must stay silent
	if got := explorationNote(30, "plan"); got != "" {
		t.Fatalf("plan mode must not warn, got %q", got)
	}
	// disabled
	ExploreWarnRounds = 0
	if got := explorationNote(50, "default"); got != "" {
		t.Fatalf("0 disables the reminder, got %q", got)
	}
}

func TestBashLooksMutating(t *testing.T) {
	readOnly := []string{
		"Get-Content x.txt",
		"Select-String -Path a.py -Pattern foo",
		"ls -la",
		"git status --short",
		"Get-ChildItem -Recurse",
		"python -c \"print(1)\"",
		"cmd /c echo hi 2>&1",
		"grep -rn foo .",
	}
	for _, c := range readOnly {
		if bashLooksMutating(c) {
			t.Fatalf("read-only command flagged as mutating: %q", c)
		}
	}
	writes := []string{
		"echo x > out.txt",
		"echo x >> out.txt",
		"cp a b",
		"Remove-Item -Recurse foo",
		"Set-Content -Path a.txt -Value x",
		"unzip -o pkg.zip",
		"sed -i 's/a/b/' f",
		"pip install requests",
		"git commit -m x",
		"mkdir build",
	}
	for _, c := range writes {
		if !bashLooksMutating(c) {
			t.Fatalf("write command not detected: %q", c)
		}
	}
}
