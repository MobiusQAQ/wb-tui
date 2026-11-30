package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/MobiusQAQ/wb-tui/internal/agent"
	"github.com/MobiusQAQ/wb-tui/internal/tui"
	"github.com/MobiusQAQ/wb-tui/internal/wb"
	tea "github.com/charmbracelet/bubbletea"
	"golang.org/x/term"

	// Pin the assumed terminal background at init time so bubbletea's own
	// init() cannot block on the 5s OSC 11 probe in terminals that ignore it
	// (Windows ConPTY, mosh, bare ptys). Kept as a direct import of main so the
	// guarantee survives any refactor inside internal/tui.
	_ "github.com/MobiusQAQ/wb-tui/internal/termfix"
)

type cliArgs struct {
	command       string
	model         string
	effort        string
	approval      agent.ApprovalPolicy
	approvalSet   bool
	mode          string
	modeSet       bool
	systemPrompt  string
	cwd           string
	addDirs       []string
	continueSess  bool
	resumeID      string
	hasResumeFlag bool
	noBrowser     bool
	apiKey        bool
	includeAll    bool
	staticModels  bool
	asJson        bool
	noMouse       bool
	theme         string
	themeSet      bool
	printMode     bool
	printTools    bool
	positional    []string
}

func parseCLI(raw []string) cliArgs {
	out := cliArgs{
		command:  "tui",
		approval: agent.PolicyAsk,
		mode:     "default",
		theme:    "dark",
	}
	args := raw
	if len(args) > 0 {
		switch args[0] {
		case "login", "--login":
			out.command = "login"
			args = args[1:]
		case "logout", "--logout":
			out.command = "logout"
			args = args[1:]
		case "status", "whoami", "--status":
			out.command = "status"
			args = args[1:]
		case "models":
			out.command = "models"
			args = args[1:]
		case "sessions":
			out.command = "sessions"
			args = args[1:]
		case "version", "-v", "--version":
			out.command = "version"
			args = args[1:]
		case "help":
			out.command = "help"
			args = args[1:]
		case "continue":
			out.continueSess = true
			args = args[1:]
		case "resume":
			out.hasResumeFlag = true
			args = args[1:]
			if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
				out.resumeID = args[0]
				args = args[1:]
			}
		}
	}

	for i := 0; i < len(args); i++ {
		a := args[i]
		nextVal := func() string {
			if i+1 < len(args) {
				i++
				return args[i]
			}
			return ""
		}
		switch {
		case a == "-h" || a == "--help":
			out.command = "help"
		case a == "-v" || a == "--version":
			out.command = "version"
		case a == "-c" || a == "--continue":
			out.continueSess = true
		case a == "-r" || a == "--resume":
			out.hasResumeFlag = true
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				out.resumeID = args[i]
			}
		case strings.HasPrefix(a, "--resume="):
			out.hasResumeFlag = true
			out.resumeID = strings.TrimPrefix(a, "--resume=")
		case a == "-m" || a == "--model":
			out.model = nextVal()
		case strings.HasPrefix(a, "--model="):
			out.model = strings.TrimPrefix(a, "--model=")
		case a == "--effort":
			out.effort = nextVal()
		case strings.HasPrefix(a, "--effort="):
			out.effort = strings.TrimPrefix(a, "--effort=")
		case a == "--approval":
			out.approval = agent.ApprovalPolicy(strings.ToLower(nextVal()))
			out.approvalSet = true
		case strings.HasPrefix(a, "--approval="):
			out.approval = agent.ApprovalPolicy(strings.ToLower(strings.TrimPrefix(a, "--approval=")))
			out.approvalSet = true
		case a == "--mode":
			out.mode = strings.ToLower(nextVal())
			out.modeSet = true
		case strings.HasPrefix(a, "--mode="):
			out.mode = strings.ToLower(strings.TrimPrefix(a, "--mode="))
			out.modeSet = true
		case a == "-s" || a == "--system":
			out.systemPrompt = nextVal()
		case strings.HasPrefix(a, "--system="):
			out.systemPrompt = strings.TrimPrefix(a, "--system=")
		case a == "--cwd" || a == "-C":
			out.cwd = nextVal()
		case strings.HasPrefix(a, "--cwd="):
			out.cwd = strings.TrimPrefix(a, "--cwd=")
		case a == "--add-dir":
			if d := nextVal(); d != "" {
				out.addDirs = append(out.addDirs, d)
			}
		case strings.HasPrefix(a, "--add-dir="):
			out.addDirs = append(out.addDirs, strings.TrimPrefix(a, "--add-dir="))
		case a == "--no-browser":
			out.noBrowser = true
		case a == "--api-key":
			out.apiKey = true
		case a == "--all":
			out.includeAll = true
		case a == "--static":
			out.staticModels = true
		case a == "--json":
			out.asJson = true
		case a == "--no-mouse":
			out.noMouse = true
		case a == "-p" || a == "--print":
			out.printMode = true
		case a == "--tools":
			out.printTools = true
			out.printMode = true
		case a == "--theme":
			out.theme = nextVal()
			out.themeSet = true
		case strings.HasPrefix(a, "--theme="):
			out.theme = strings.TrimPrefix(a, "--theme=")
			out.themeSet = true
		default:
			if !strings.HasPrefix(a, "-") {
				out.positional = append(out.positional, a)
			}
		}
	}
	return out
}

// resolveApproval picks the effective approval policy. `-p` must stay
// deny-by-default for tools even when tui-config.json says full-auto: the
// documented contract is that writes/commands need an explicit --approval, and
// silently inheriting an interactive "full-auto" would run them unattended.
func resolveApproval(args cliArgs, cfg wb.TUIConfig) agent.ApprovalPolicy {
	if args.approvalSet {
		return args.approval
	}
	if args.printMode {
		return agent.PolicyAsk
	}
	if cfg.Approval != "" {
		if p := agent.ApprovalPolicy(cfg.Approval); validApproval(p) {
			return p
		}
	}
	return agent.PolicyAsk
}

// validApproval reports whether p is one of the five documented policies.
// Unknown values silently degraded to "ask" while the UI still displayed the
// typo, so `--approval turboo` looked like turbo but prompted on every write.
func validApproval(p agent.ApprovalPolicy) bool {
	switch p {
	case agent.PolicyAsk, agent.PolicyAutoEdit, agent.PolicyFullAuto, agent.PolicyTurbo, agent.PolicyStrict:
		return true
	}
	return false
}

func printHelp() {
	fmt.Printf(`WorkBuddy TUI (v%s) — Codex 风格交互式终端界面（适配 Windows 10 & SSH）

用法:
  workbuddy-tui [选项]
  workbuddy-tui <子命令> [选项]

子命令:
  login [--no-browser] [--api-key]  登录 WorkBuddy（与 workbuddy-cli 共用凭据）
  logout                            退出登录并清除本地 CLI 凭据
  status, whoami                    查看当前登录与 WBIPC 状态
  models [--all] [--static]         扫描服务端可用模型
  sessions                          列出已保存会话
  continue                          继续当前目录最近一次会话
  resume [id]                       恢复指定 id/前缀 的会话
  version                           查看版本号

非交互模式:
  -p, --print <prompt>              单次问答后退出（答案写 stdout，可直接管道/重定向）
  --tools                           在 -p 模式下启用工具循环（read/write/bash），
                                    需配合 --approval；默认 strict 只读，full-auto/turbo 才放行写入与命令
  --json                            与 -p 合用，输出 {"ok":true,"text":...,"usage":...} 结构化结果

TUI 选项:
  -c, --continue                    继续当前目录最近一条会话
  -r, --resume [id]                 按 id 或唯一前缀恢复会话
  -m, --model <id|alias>            指定模型或别名（如 hy4, deepseek, glm）
  --effort <level>                  思考深度: minimal|low|medium|high|xhigh|max|off
  -s, --system <prompt|@file>       附加系统提示词（支持 @文件路径，不截断）
  --approval <policy>               审批策略: ask (默认)|auto-edit|full-auto|turbo|strict
  --mode <mode>                     运行模式: default|plan
  -C, --cwd <dir>                   指定工作目录（默认为当前目录）
  --add-dir <dir>                   额外放行的工作目录（可多次指定）
  --no-mouse                        默认关闭鼠标捕获（便于 SSH 直接划词复制）
  --theme <dark|light>              颜色主题（默认 dark）
  -h, --help                        显示帮助信息
`, wb.Version)
}

func runLoginCLI(args cliArgs) int {
	if args.apiKey {
		key := strings.TrimSpace(os.Getenv("WORKBUDDY_API_KEY"))
		if key == "" {
			if !term.IsTerminal(int(os.Stdin.Fd())) {
				fmt.Fprintln(os.Stderr, "请设置环境变量 WORKBUDDY_API_KEY，或在交互终端运行 login --api-key")
				return 1
			}
			fmt.Fprint(os.Stderr, "WorkBuddy API 密钥（输入不回显）: ")
			raw, err := term.ReadPassword(int(os.Stdin.Fd()))
			fmt.Fprintln(os.Stderr)
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				return 1
			}
			key = strings.TrimSpace(string(raw))
		}
		sess, err := wb.LoginWithAPIKey(key)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			return 1
		}
		fmt.Printf("登录成功。已保存 API 密钥 (%s)\n凭据已保存至: %s\n", sess.Account.UID, wb.AuthFilePath())
		return 0
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	ch, err := wb.StartBrowserLogin(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	fmt.Fprintf(os.Stderr, "请在浏览器中完成 WorkBuddy 登录:\n%s\n\n", ch.AuthURL)
	if !args.noBrowser {
		if !wb.OpenExternalURL(ch.AuthURL) {
			fmt.Fprintln(os.Stderr, "未能自动打开浏览器（SSH 环境请手动复制上方链接到本机浏览器打开）。")
		}
	}
	fmt.Fprintln(os.Stderr, "等待登录完成...")
	sess, err := wb.PollBrowserLogin(ctx, ch.State)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	who := "Unknown"
	if sess.Account != nil {
		if sess.Account.Nickname != "" {
			who = sess.Account.Nickname
		} else if sess.Account.UID != "" {
			who = sess.Account.UID
		}
	}
	fmt.Printf("登录成功！当前账号: %s\n凭据已保存至: %s\n", who, wb.AuthFilePath())
	return 0
}

func runStatusCLI(asJson bool) int {
	info := wb.GetStatusInfo()
	if asJson {
		b, _ := json.MarshalIndent(map[string]any{"ok": true, "data": info}, "", "  ")
		fmt.Println(string(b))
		return 0
	}
	state := "未登录"
	if info.CLILoggedIn {
		state = "已登录"
	}
	fmt.Printf("CLI 独立登录: %s\n", state)
	if info.CLILoggedIn {
		who := "(未知用户)"
		if info.Account != nil {
			if info.Account.Nickname != "" {
				who = info.Account.Nickname
			} else if info.Account.UID != "" {
				who = info.Account.UID
			}
		}
		fmt.Printf("当前账号: %s\n", who)
		fmt.Printf("登录方式: %s\n", info.AuthSource)
		if info.Domain != "" {
			fmt.Printf("账号域名: %s\n", info.Domain)
		}
		fmt.Printf("接口地址: %s\n", info.APIOrigin)
		if info.ExpiresAt != "" {
			fmt.Printf("Token 过期时间: %s\n", info.ExpiresAt)
		}
		fmt.Printf("凭据文件: %s\n", info.AuthFile)
	}
	ipc := "未运行"
	if info.DesktopWBIPCRunning {
		ipc = "运行中"
	}
	fmt.Printf("桌面端 WBIPC: %s\n", ipc)
	return 0
}

func runModelsCLI(args cliArgs) int {
	var models []wb.ModelInfo
	source := "static"
	if !args.staticModels {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		res, err := wb.ScanAvailableModels(ctx, args.includeAll)
		cancel()
		if err != nil {
			fmt.Fprintf(os.Stderr, "扫描服务端模型失败 (%v)，回退到内置清单：\n\n", err)
			models = wb.StaticModels()
		} else if len(res.Models) > 0 {
			models = res.Models
			source = res.Source
		} else {
			models = wb.StaticModels()
			if res.Reason != "" {
				fmt.Fprintf(os.Stderr, "提示: %s，以下为内置静态模型清单。\n\n", res.Reason)
			}
		}
	} else {
		models = wb.StaticModels()
	}

	if args.asJson {
		b, _ := json.MarshalIndent(map[string]any{"ok": true, "source": source, "count": len(models), "models": models}, "", "  ")
		fmt.Println(string(b))
		return 0
	}

	aliases := wb.ReverseAliasMap()
	fmt.Printf("WorkBuddy 可用模型列表 (来源: %s, 共 %d 个):\n\n", source, len(models))
	for _, m := range models {
		aliasStr := ""
		if a := aliases[m.ID]; len(a) > 0 {
			aliasStr = " (简写: " + strings.Join(a, ", ") + ")"
		}
		title := ""
		if m.Name != "" && m.Name != m.ID {
			title = " — " + m.Name
		}
		credits := ""
		if m.Credits != "" {
			credits = " [" + m.Credits + "]"
		}
		fmt.Printf("  %s%s%s%s\n", m.ID, aliasStr, title, credits)
	}
	return 0
}

func runSessionsCLI(asJson bool) int {
	sessions := wb.ListSessions()
	if asJson {
		b, _ := json.MarshalIndent(map[string]any{"ok": true, "sessions": sessions}, "", "  ")
		fmt.Println(string(b))
		return 0
	}
	if len(sessions) == 0 {
		fmt.Println("还没有保存的会话。")
		return 0
	}
	fmt.Print("已保存的会话（最近在前）:\n\n")
	for i, s := range sessions {
		if i >= 30 {
			break
		}
		when := "-"
		if s.UpdatedAt > 0 {
			when = time.UnixMilli(s.UpdatedAt).Local().Format("2006-01-02 15:04")
		}
		title := s.Title
		if title == "" {
			title = "(无标题)"
		}
		fmt.Printf("  %s  %s  %s\n    %s  %s\n", s.ID, when, s.Model, title, s.Cwd)
	}
	return 0
}

func main() {
	args := parseCLI(os.Args[1:])

	switch args.command {
	case "help":
		printHelp()
		return
	case "version":
		extra := ""
		if wb.Commit != "" {
			extra += " (" + wb.Commit
			if wb.BuildDate != "" {
				extra += " " + wb.BuildDate
			}
			extra += ")"
		}
		fmt.Printf("workbuddy-tui %s%s\n", wb.Version, extra)
		return
	case "login":
		os.Exit(runLoginCLI(args))
	case "logout":
		had, _, removalErr := wb.Logout(context.Background())
		if removalErr != nil {
			fmt.Fprintf(os.Stderr, "Error: %v（请手动删除 %s）\n", removalErr, wb.AuthFilePath())
			os.Exit(1)
		}
		if !had {
			fmt.Println("当前未登录 CLI 会话。")
		} else {
			fmt.Println("已退出登录并清理本地 CLI 凭据。")
		}
		return
	case "status":
		os.Exit(runStatusCLI(args.asJson))
	case "models":
		os.Exit(runModelsCLI(args))
	case "sessions":
		os.Exit(runSessionsCLI(args.asJson))
	}

	cwd := args.cwd
	if cwd == "" {
		var err error
		cwd, err = os.Getwd()
		if err != nil {
			cwd = "."
		}
	}

	var session *wb.Session
	if args.resumeID != "" {
		s, err := wb.LoadSession(args.resumeID)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		if s == nil {
			fmt.Fprintf(os.Stderr, "找不到会话 %s\n", args.resumeID)
			os.Exit(1)
		}
		session = s
	} else if args.continueSess {
		session = wb.LatestSession(cwd)
		if session == nil {
			fmt.Fprintln(os.Stderr, "当前目录没有可继续的会话，将开启新会话。")
		}
	} else if args.hasResumeFlag {
		// If --resume passed without ID, print sessions if not TTY or start fresh and let user pick /sessions.
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			os.Exit(runSessionsCLI(args.asJson))
		}
	}

	cfg := wb.LoadTUIConfig()

	// Validate once, before either mode runs, so `-p` and the TUI reject the same
	// inputs (print mode used to ignore an invalid --effort and a typo'd
	// --approval instead of failing).
	if args.approvalSet && !validApproval(args.approval) {
		fmt.Fprintln(os.Stderr, "Error: 审批策略只能是 ask、auto-edit、full-auto、turbo 或 strict")
		os.Exit(1)
	}
	if cfg.Approval != "" && !validApproval(agent.ApprovalPolicy(cfg.Approval)) {
		fmt.Fprintf(os.Stderr, "警告: tui-config.json 里的 approval=%q 无效，已忽略\n", cfg.Approval)
		cfg.Approval = ""
	}
	if args.effort != "" {
		if _, ok := wb.ParseEffort(args.effort); !ok {
			fmt.Fprintln(os.Stderr, "Error: 思考等级只能是 minimal、low、medium、high、xhigh、max 或 off")
			os.Exit(1)
		}
	}
	// Non-interactive mode should honour the same persisted defaults as the TUI.
	if args.model == "" {
		args.model = cfg.Model
	}
	if args.effort == "" {
		args.effort = cfg.Effort
	}
	args.approval = resolveApproval(args, cfg)
	args.approvalSet = true
	if !args.modeSet && cfg.Mode != "" {
		args.mode = cfg.Mode
	}

	// Runtime limits (tool timeout, output caps, tool rounds, context window)
	// come from tui-config.json, with WB_* environment variables taking priority.
	agent.ApplyLimits(cfg)
	// Client version strings feed the User-Agent; allow following the desktop
	// client release train without rebuilding.
	wb.ApplyClientVersions()

	// Non-interactive mode: one turn, answer on stdout, then exit. Used by
	// scripts and CI (`workbuddy-tui -p "..."`, optionally with --tools).
	if args.printMode {
		os.Exit(runPrint(args, strings.Join(args.positional, " ")))
	}

	model := args.model
	if model == "" {
		model = cfg.Model
	}
	var effort string
	if args.effort != "" {
		parsed, ok := wb.ParseEffort(args.effort)
		if !ok {
			fmt.Fprintln(os.Stderr, "Error: 思考等级只能是 minimal、low、medium、high、xhigh、max 或 off")
			os.Exit(1)
		}
		effort = parsed
	} else {
		effort = cfg.Effort
	}
	approval := args.approval // already resolved by resolveApproval()
	mode := args.mode
	if !args.modeSet && cfg.Mode != "" {
		mode = cfg.Mode
	}
	theme := args.theme
	if !args.themeSet && cfg.Theme != "" {
		theme = cfg.Theme
	}
	mouseEnabled := !args.noMouse
	if !args.noMouse && cfg.MouseEnabled != nil {
		mouseEnabled = *cfg.MouseEnabled
	}
	showThinking := true
	if cfg.ShowThinking != nil {
		showThinking = *cfg.ShowThinking
	}
	verboseTools := false
	if cfg.VerboseTools != nil {
		verboseTools = *cfg.VerboseTools
	}

	var customSystem string
	if args.systemPrompt != "" {
		resolved, err := agent.ResolveSystemArg(args.systemPrompt)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		customSystem = resolved
	}

	tui.InitColorProfile()
	m := tui.NewModel(tui.Options{
		Cwd:            cwd,
		AdditionalDirs: args.addDirs,
		Session:        session,
		Model:          model,
		Effort:         effort,
		Approval:       approval,
		Mode:           mode,
		Theme:          theme,
		MouseEnabled:   mouseEnabled,
		ShowThinking:   showThinking,
		VerboseTools:   verboseTools,
		CustomSystem:   customSystem,
	})

	progOpts := []tea.ProgramOption{tea.WithAltScreen()}
	if mouseEnabled {
		progOpts = append(progOpts, tea.WithMouseCellMotion())
	}
	p := tea.NewProgram(m, progOpts...)
	if _, err := p.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}
