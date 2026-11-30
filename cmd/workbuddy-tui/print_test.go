package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MobiusQAQ/wb-tui/internal/agent"
	"github.com/MobiusQAQ/wb-tui/internal/wb"
)

func TestParseCLIPrintMode(t *testing.T) {
	args := parseCLI([]string{"-p", "hello", "world"})
	if !args.printMode {
		t.Fatal("-p should enable print mode")
	}
	if args.printTools {
		t.Fatal("--tools should not be implied by -p")
	}
	if got := strings.Join(args.positional, " "); got != "hello world" {
		t.Fatalf("positional = %q", got)
	}
}

func TestParseCLIToolsImpliesPrint(t *testing.T) {
	args := parseCLI([]string{"--tools", "--approval", "full-auto", "do", "it"})
	if !args.printTools || !args.printMode {
		t.Fatalf("--tools should imply print mode: tools=%v print=%v", args.printTools, args.printMode)
	}
	if args.approval != agent.PolicyFullAuto {
		t.Fatalf("approval = %q", args.approval)
	}
	if got := strings.Join(args.positional, " "); got != "do it" {
		t.Fatalf("positional = %q", got)
	}
}

func TestParseCLIPrintWithModelAndJson(t *testing.T) {
	args := parseCLI([]string{"-p", "--json", "-m", "hy4", "question"})
	if !args.asJson || args.model != "hy4" || !args.printMode {
		t.Fatalf("unexpected parse: %+v", args)
	}
	if got := strings.Join(args.positional, " "); got != "question" {
		t.Fatalf("positional = %q", got)
	}
}

func TestResolvePrintPromptEmpty(t *testing.T) {
	if _, err := resolvePrintPrompt(cliArgs{}, "   "); err == nil {
		t.Fatal("blank prompt should error")
	}
	if got, err := resolvePrintPrompt(cliArgs{}, "  hi  "); err != nil || got != "hi" {
		t.Fatalf("prompt = %q err = %v", got, err)
	}
}

func TestTrimEmptySystem(t *testing.T) {
	in := []wb.Message{
		{Role: "system", Content: "  "},
		{Role: "system", Content: "real system"},
		{Role: "user", Content: "q"},
	}
	out := trimEmptySystem(in)
	if len(out) != 2 {
		t.Fatalf("len = %d, want 2", len(out))
	}
	if out[0].Role != "system" || out[0].Content != "real system" {
		t.Fatalf("first = %+v", out[0])
	}
}

func TestPrintResultJSONShape(t *testing.T) {
	// guard the wire shape scripts will parse
	r := printResult{OK: true, Text: "hi", Model: "hy4", Usage: &wb.UsageInfo{TotalTokens: 3}}
	if r.SessionID != "" {
		t.Fatal("sessionId should be omitted when empty")
	}
	if !r.OK || r.Text != "hi" {
		t.Fatalf("unexpected: %+v", r)
	}
}

func TestPreparePrintSessionResolvesSystemFile(t *testing.T) {
	dir := t.TempDir()
	sysFile := filepath.Join(dir, "sys.md")
	if err := os.WriteFile(sysFile, []byte("CUSTOM_SYSTEM_MARKER"), 0o644); err != nil {
		t.Fatal(err)
	}
	session, _, _, err := preparePrintSession(cliArgs{systemPrompt: "@" + sysFile})
	if err != nil {
		t.Fatalf("preparePrintSession: %v", err)
	}
	content, _ := session.Messages[0].Content.(string)
	if !strings.Contains(content, "CUSTOM_SYSTEM_MARKER") {
		t.Fatalf("system file content missing, got: %q", content)
	}
	if strings.Contains(content, "@"+sysFile) {
		t.Fatalf("raw @path leaked into system prompt")
	}
}

// `-p --tools` must stay deny-by-default even when tui-config.json says
// full-auto: inheriting an interactive full-auto would run writes and commands
// unattended, which the documented contract forbids.
func TestPrintModeDoesNotInheritFullAuto(t *testing.T) {
	cfg := wb.TUIConfig{Approval: string(agent.PolicyFullAuto)}
	args := cliArgs{printMode: true, printTools: true}
	if got := resolveApproval(args, cfg); got != agent.PolicyAsk {
		t.Fatalf("print mode default approval = %v, want ask (deny-by-default)", got)
	}
	// An explicit flag still wins.
	args.approvalSet = true
	args.approval = agent.PolicyFullAuto
	if got := resolveApproval(args, cfg); got != agent.PolicyFullAuto {
		t.Fatalf("explicit --approval ignored: %v", got)
	}
	// The interactive TUI keeps honouring the stored preference.
	tuiArgs := cliArgs{}
	if got := resolveApproval(tuiArgs, cfg); got != agent.PolicyFullAuto {
		t.Fatalf("TUI should honour config approval, got %v", got)
	}
}
