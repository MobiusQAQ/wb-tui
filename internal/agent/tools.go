package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/MobiusQAQ/wb-tui/internal/wb"
	"golang.org/x/text/encoding/simplifiedchinese"
)

// Tool limits are variables rather than constants so ApplyLimits can override
// them from tui-config.json or WB_* environment variables at startup.
var (
	MaxToolOutputRunes = DefaultMaxToolOutputRunes
	MaxCmdOutputBytes  = DefaultMaxCmdOutputBytes
	CmdTimeout         = DefaultCmdTimeout
)

func AllTools() []wb.ToolDef {
	bashDesc := "Run a shell command in the working directory."
	if runtime.GOOS == "windows" {
		bashDesc = "Run a PowerShell command in the working directory on Windows."
	}
	return []wb.ToolDef{
		{
			Type: "function",
			Function: wb.ToolFunction{
				Name:        "read_file",
				Description: "Read a UTF-8 text file in the working directory.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path":       map[string]any{"type": "string", "description": "File path, absolute or relative to the working directory."},
						"start_line": map[string]any{"type": "integer", "description": "Optional 1-based start line."},
						"end_line":   map[string]any{"type": "integer", "description": "Optional 1-based end line."},
					},
					"required": []string{"path"},
				},
			},
		},
		{
			Type: "function",
			Function: wb.ToolFunction{
				Name:        "list_dir",
				Description: "List files and directories.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path": map[string]any{"type": "string", "description": "Directory path. Defaults to the working directory."},
					},
				},
			},
		},
		{
			Type: "function",
			Function: wb.ToolFunction{
				Name:        "write_file",
				Description: "Create or overwrite a UTF-8 text file.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path":    map[string]any{"type": "string"},
						"content": map[string]any{"type": "string"},
					},
					"required": []string{"path", "content"},
				},
			},
		},
		{
			Type: "function",
			Function: wb.ToolFunction{
				Name:        "bash",
				Description: bashDesc,
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"command": map[string]any{"type": "string"},
					},
					"required": []string{"command"},
				},
			},
		},
	}
}

func PlanTools() []wb.ToolDef {
	var out []wb.ToolDef
	for _, t := range AllTools() {
		if t.Function.Name == "read_file" || t.Function.Name == "list_dir" {
			out = append(out, t)
		}
	}
	return out
}

type ToolArgs struct {
	Path      string `json:"path"`
	Content   string `json:"content"`
	Command   string `json:"command"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`

	// ParseErr is set when the model emitted arguments that are not valid JSON
	// (truncated stream, single quotes, comments). Swallowing it used to turn
	// `bash{"commnd":"..."}` into `bash -lc ""` and report exit 0, so the model
	// believed a command had run.
	ParseErr error `json:"-"`
}

func ParseToolArgs(raw string) ToolArgs {
	var a ToolArgs
	if strings.TrimSpace(raw) == "" {
		return a
	}
	if err := json.Unmarshal([]byte(raw), &a); err != nil {
		a.ParseErr = err
	}
	return a
}

func ToolTitle(name string, args ToolArgs) string {
	switch name {
	case "read_file":
		return "read_file " + args.Path
	case "list_dir":
		if args.Path == "" {
			return "list_dir ."
		}
		return "list_dir " + args.Path
	case "write_file":
		return "write_file " + args.Path
	case "bash", "shell":
		cmd := strings.ReplaceAll(strings.TrimSpace(args.Command), "\n", " ")
		if len([]rune(cmd)) > 72 {
			cmd = string([]rune(cmd)[:72]) + "…"
		}
		return "bash " + cmd
	default:
		return name
	}
}

func DecodeConsoleText(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	if utf8.Valid(b) {
		return string(b)
	}
	decoded, err := simplifiedchinese.GB18030.NewDecoder().Bytes(b)
	if err == nil && utf8.Valid(decoded) {
		return string(decoded)
	}
	return string(bytes.ToValidUTF8(b, []byte("")))
}

// toolPolicy extracts the optional policy argument. When omitted, the
// boundary-enforcing default is used so existing callers stay unchanged.
func toolPolicy(policy []ApprovalPolicy) ApprovalPolicy {
	if len(policy) > 0 && policy[0] != "" {
		return policy[0]
	}
	return PolicyAsk
}

func PreviewWriteDiff(roots []string, filePath, newContent string, policy ...ApprovalPolicy) (DiffSummary, string) {
	abs := ResolvePath(roots, filePath, toolPolicy(policy))
	if abs == "" {
		return DiffSummary{}, ""
	}
	oldBytes, err := os.ReadFile(abs)
	if err != nil {
		return BuildDiffSummary("", newContent, false, 20), abs
	}
	return BuildDiffSummary(DecodeConsoleText(oldBytes), newContent, true, 20), abs
}

type EditSnapshot struct {
	Path      string
	Existed   bool
	PrevBytes []byte
}

type ToolExecResult struct {
	Output   string
	Preview  string
	Diff     *DiffSummary
	Snapshot *EditSnapshot
	Err      error
}

func ExecuteTool(ctx context.Context, roots []string, name string, args ToolArgs, policy ...ApprovalPolicy) ToolExecResult {
	if args.ParseErr != nil {
		msg := fmt.Sprintf("工具参数不是合法 JSON，无法执行 %s: %v（请重新发送完整的 arguments）", name, args.ParseErr)
		return ToolExecResult{Output: msg, Preview: "invalid arguments", Err: args.ParseErr}
	}
	pol := toolPolicy(policy)
	switch name {
	case "read_file":
		return execReadFile(roots, args, pol)
	case "list_dir":
		return execListDir(roots, args, pol)
	case "write_file":
		return execWriteFile(roots, args, pol)
	case "bash", "shell":
		return execBash(ctx, roots, args.Command)
	default:
		return ToolExecResult{Output: fmt.Sprintf("未知工具: %s", name)}
	}
}

func execReadFile(roots []string, args ToolArgs, policy ApprovalPolicy) ToolExecResult {
	abs := ResolvePath(roots, args.Path, policy)
	if abs == "" {
		msg := fmt.Sprintf("拒绝读取工作区之外的文件: %s", args.Path)
		return ToolExecResult{Output: msg, Preview: msg}
	}
	if blocked, reason := IsSensitivePath(abs); blocked {
		return ToolExecResult{Output: reason, Preview: "Blocked sensitive file", Err: errors.New(reason)}
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return ToolExecResult{Output: fmt.Sprintf("读取失败: %v", err), Err: err}
	}
	text := DecodeConsoleText(data)
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if args.StartLine > 0 || args.EndLine > 0 {
		start := args.StartLine
		if start < 1 {
			start = 1
		}
		end := args.EndLine
		if end <= 0 || end > len(lines) {
			end = len(lines)
		}
		if start <= len(lines) && start <= end {
			lines = lines[start-1 : end]
			text = strings.Join(lines, "\n")
		} else {
			text = ""
		}
	}
	shown := capToolOutput("read_file", text)
	preview := fmt.Sprintf("Read %d lines from %s", len(lines), args.Path)
	return ToolExecResult{Output: shown, Preview: preview}
}

func execListDir(roots []string, args ToolArgs, policy ApprovalPolicy) ToolExecResult {
	target := args.Path
	if target == "" {
		target = "."
	}
	local := ResolvePath(roots, target, policy)
	if local == "" {
		msg := fmt.Sprintf("拒绝列出工作区之外的目录: %s", target)
		return ToolExecResult{Output: msg, Preview: msg}
	}
	entries, err := os.ReadDir(local)
	if err != nil {
		return ToolExecResult{Output: fmt.Sprintf("列目录失败: %v", err), Err: err}
	}
	var lines []string
	for i, e := range entries {
		if i >= 200 {
			break
		}
		kind := "f "
		if e.IsDir() {
			kind = "d "
		}
		lines = append(lines, kind+e.Name())
	}
	out := strings.Join(lines, "\n")
	if out == "" {
		out = "(空目录)"
	}
	return ToolExecResult{
		Output:  capToolOutput("bash", out),
		Preview: fmt.Sprintf("Listed %d entries", len(lines)),
	}
}

func execWriteFile(roots []string, args ToolArgs, policy ApprovalPolicy) ToolExecResult {
	abs := ResolvePath(roots, args.Path, policy)
	if abs == "" {
		msg := fmt.Sprintf("拒绝写入工作区之外的文件: %s", args.Path)
		return ToolExecResult{Output: msg, Preview: msg}
	}
	if blocked, reason := IsSensitivePath(abs); blocked {
		return ToolExecResult{Output: reason, Preview: "Blocked sensitive file", Err: errors.New(reason)}
	}
	prevBytes, readErr := os.ReadFile(abs)
	snap := &EditSnapshot{
		Path:      abs,
		Existed:   readErr == nil,
		PrevBytes: prevBytes,
	}
	diff, _ := PreviewWriteDiff(roots, args.Path, args.Content, policy)
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return ToolExecResult{Output: fmt.Sprintf("创建目录失败: %v", err), Err: err}
	}
	if err := os.WriteFile(abs, []byte(args.Content), 0o644); err != nil {
		return ToolExecResult{Output: fmt.Sprintf("写入失败: %v", err), Err: err}
	}
	preview := fmt.Sprintf("Wrote %s (+%d / -%d)", args.Path, diff.Added, diff.Removed)
	return ToolExecResult{
		Output:   fmt.Sprintf("已写入 %s", abs),
		Preview:  preview,
		Diff:     &diff,
		Snapshot: snap,
	}
}

type limitedBuf struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	truncated bool
}

func (l *limitedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.buf.Len() >= MaxCmdOutputBytes {
		l.truncated = true
		return len(p), nil
	}
	rem := MaxCmdOutputBytes - l.buf.Len()
	if len(p) > rem {
		l.buf.Write(p[:rem])
		l.truncated = true
		return len(p), nil
	}
	return l.buf.Write(p)
}

func (l *limitedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	text := DecodeConsoleText(l.buf.Bytes())
	if l.truncated {
		text += "\n[truncated]"
	}
	return text
}

// RunShellCommand runs an arbitrary shell command for the TUI '!' shell
// mode in the first workspace root. It reuses execBash so Windows uses
// powershell.exe with UTF-8 I/O, POSIX uses bash -lc, and output is
// truncated and decorated with the exit code consistently.
func RunShellCommand(roots []string, command string) (string, error) {
	res := execBash(context.Background(), roots, command)
	return res.Output, res.Err
}

func execBash(ctx context.Context, roots []string, command string) ToolExecResult {
	var cwd string
	if len(roots) > 0 {
		cwd = roots[0]
	}
	runCtx, cancel := context.WithTimeout(ctx, CmdTimeout)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		psScript := "[Console]::OutputEncoding = [System.Text.Encoding]::UTF8; $OutputEncoding = [System.Text.Encoding]::UTF8; " + command
		if _, err := exec.LookPath("powershell.exe"); err == nil {
			cmd = exec.CommandContext(runCtx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", psScript)
		} else {
			cmd = exec.CommandContext(runCtx, "cmd.exe", "/C", command)
		}
	} else {
		cmd = exec.CommandContext(runCtx, "bash", "-lc", command)
	}
	if cwd != "" {
		cmd.Dir = cwd
	}
	// Cancel the whole process group (not just bash) and never block forever on
	// pipes inherited by grandchildren: `sleep 3; echo hi` or `npm run dev &`
	// used to keep cmd.Wait() alive long past CmdTimeout, which froze the turn
	// (Esc and the timeout were both useless).
	configureCmd(cmd)
	cmd.WaitDelay = 2 * time.Second

	var out limitedBuf
	cmd.Stdout = &out
	cmd.Stderr = &out

	err := cmd.Run()
	if errors.Is(ctx.Err(), context.Canceled) {
		return ToolExecResult{Output: "命令已取消", Err: ctx.Err()}
	}
	exitCode := 0
	if err != nil {
		// Check the deadline BEFORE ExitError: a command killed by the timeout
		// context surfaces as *exec.ExitError with code -1, so testing ExitError
		// first silently reported timeouts as a plain non-zero exit.
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			limit := CmdTimeout.String()
			return ToolExecResult{
				Output:  capToolOutput("bash", out.String()+"\n[command timed out after "+limit+"]"),
				Preview: "Timed out (" + limit + ")",
				Err:     err,
			}
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			return ToolExecResult{
				Output:  fmt.Sprintf("执行失败: %v", err),
				Preview: err.Error(),
				Err:     err,
			}
		}
	}
	text := out.String()
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	text += fmt.Sprintf("exit %d", exitCode)
	return ToolExecResult{
		Output:  capToolOutput("bash", text),
		Preview: fmt.Sprintf("exit %d", exitCode),
	}
}

// capToolOutput bounds what a tool hands back to the model. Oversized output is
// written to disk first so nothing is lost: the model gets the head plus the
// path, and can read_file the rest if it actually needs it. Truncating without a
// trail made the model assume it had seen everything.
func capToolOutput(tool, s string) string {
	max := MaxToolOutputRunes
	if max <= 0 {
		return s
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	// Keep both ends: error messages and exit summaries live at the tail, and a
	// head-only cut made the model re-run the same command to see them (the most
	// common repeat pattern in long sessions).
	headN := max * 3 / 4
	tailN := max - headN
	head := string(runes[:headN])
	tail := string(runes[len(runes)-tailN:])
	total := len(runes)
	path, err := wb.SaveToolOutput(tool, s)
	body := head + fmt.Sprintf("\n...（中间略去 %d 字符）...\n", total-headN-tailN) + tail
	if err != nil {
		return body + fmt.Sprintf("\n[输出已截断：共 %d 字符，显示首 %d + 尾 %d 字符]", total, headN, tailN)
	}
	return body + fmt.Sprintf("\n[输出已截断：共 %d 字符；完整内容已保存到 %s（可用 read_file 分段读取）]", total, path)
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "\n[truncated]"
}
