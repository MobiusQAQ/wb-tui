package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/MobiusQAQ/wb-tui/internal/agent"
	"github.com/MobiusQAQ/wb-tui/internal/wb"
)

// printResult is the shape emitted by `-p --json`.
type printResult struct {
	OK        bool          `json:"ok"`
	Text      string        `json:"text,omitempty"`
	SessionID string        `json:"sessionId,omitempty"`
	Model     string        `json:"model,omitempty"`
	Effort    string        `json:"effort,omitempty"`
	Tools     bool          `json:"tools,omitempty"`
	Usage     *wb.UsageInfo `json:"usage,omitempty"`
	Error     string        `json:"error,omitempty"`
}

// resolvePrintPrompt takes the prompt from the positional argument, or from
// stdin when the caller pipes it in (`cat task.md | workbuddy-tui -p`).
func resolvePrintPrompt(args cliArgs, positional string) (string, error) {
	p := strings.TrimSpace(positional)
	if p != "" {
		return p, nil
	}
	if fi, err := os.Stdin.Stat(); err == nil && (fi.Mode()&os.ModeCharDevice) == 0 {
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			return "", fmt.Errorf("读取 stdin 失败: %w", err)
		}
		if p = strings.TrimSpace(string(data)); p != "" {
			return p, nil
		}
	}
	return "", fmt.Errorf("缺少 prompt：用法 workbuddy-tui -p \"你的问题\"（或从 stdin 管道传入）")
}

// preparePrintSession resolves cwd/roots/model/effort and loads or creates the
// session that the answer will be attached to, mirroring the TUI startup path.
func preparePrintSession(args cliArgs) (*wb.Session, []string, string, error) {
	cwd := args.cwd
	if cwd == "" {
		var err error
		cwd, err = os.Getwd()
		if err != nil {
			cwd = "."
		}
	}
	roots := agent.CollectRoots(cwd, args.addDirs)
	wsInfo := agent.GetWorkspaceInfo(roots)

	var session *wb.Session
	switch {
	case args.resumeID != "":
		s, err := wb.LoadSession(args.resumeID)
		if err != nil {
			return nil, nil, "", fmt.Errorf("加载会话失败: %w", err)
		}
		if s == nil {
			return nil, nil, "", fmt.Errorf("找不到会话 %s", args.resumeID)
		}
		session = s
	case args.continueSess:
		if s := wb.LatestSession(cwd); s != nil {
			session = s
		}
	}
	if session == nil {
		modelID := wb.ResolveModelAlias(args.model)
		if modelID == "" {
			modelID = wb.DefaultModel
		}
		requested := strings.ToLower(strings.TrimSpace(args.effort))
		if requested != "" {
			if parsed, ok := wb.ParseEffort(requested); !ok {
				return nil, nil, "", fmt.Errorf("思考等级只能是 minimal、low、medium、high、xhigh、max 或 off")
			} else {
				requested = parsed
			}
		}
		// Dropping the reason used to make `--effort High` (or a level the model
		// does not support) vanish without a word.
		effort, reason := wb.ResolveEffort(modelID, requested)
		if reason != "" {
			return nil, nil, "", fmt.Errorf("%s", reason)
		}
		session = &wb.Session{
			ID:        wb.CreateSessionID(),
			Cwd:       wsInfo.Root,
			Roots:     roots,
			Model:     modelID,
			Effort:    effort,
			Mode:      args.mode,
			Title:     "",
			CreatedAt: time.Now().UnixMilli(),
		}
	} else {
		if args.model != "" {
			if id := wb.ResolveModelAlias(args.model); id != "" {
				session.Model = id
			}
		}
		if args.effort != "" {
			parsed, ok := wb.ParseEffort(args.effort)
			if !ok {
				return nil, nil, "", fmt.Errorf("思考等级只能是 minimal、low、medium、high、xhigh、max 或 off")
			}
			if resolved, reason := wb.ResolveEffort(session.Model, parsed); reason != "" {
				return nil, nil, "", fmt.Errorf("%s", reason)
			} else {
				session.Effort = resolved
			}
		}
	}

	// Resolve `-s @file` before handing the value to the prompt builder: the
	// interactive path does this in main(); without it print mode would send the
	// literal "@<path>" string as the system prompt.
	customSystem := args.systemPrompt
	if customSystem != "" {
		resolved, err := agent.ResolveSystemArg(customSystem)
		if err != nil {
			return nil, nil, "", err
		}
		customSystem = resolved
	}

	// EnsureWorkspaceSystemPrompt puts the system prompt first (and prepends one
	// when the session has none). Prepending an extra empty system message here
	// used to leave the previous run's stale prompt squashed into Messages[1] on
	// every `-p -r`, so resumed sessions accumulated one per resume.
	agent.EnsureWorkspaceSystemPrompt(session, roots, customSystem)
	return session, roots, cwd, nil
}

func trimEmptySystem(messages []wb.Message) []wb.Message {
	out := make([]wb.Message, 0, len(messages))
	for _, m := range messages {
		if m.Role == "system" {
			if s, ok := m.Content.(string); ok && strings.TrimSpace(s) == "" {
				continue
			}
		}
		out = append(out, m)
	}
	return out
}

// runPrint executes a single non-interactive turn and writes the answer to
// stdout. Reasoning and tool activity go to stderr so `> out.txt` stays clean.
func runPrint(args cliArgs, positional string) int {
	start := time.Now()
	prompt, err := resolvePrintPrompt(args, positional)
	if err != nil {
		return printFail(args.asJson, err)
	}
	session, roots, _, err := preparePrintSession(args)
	if err != nil {
		return printFail(args.asJson, err)
	}
	session.Messages = append(session.Messages, wb.Message{Role: "user", Content: prompt})
	if session.Title == "" {
		title := []rune(prompt)
		if len(title) > 48 {
			title = title[:48]
		}
		session.Title = string(title)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var text string
	var usage *wb.UsageInfo
	exit := 0

	if !args.printTools {
		res, err := wb.CompleteChat(ctx, wb.ChatOptions{
			Model:        session.Model,
			Effort:       session.Effort,
			Messages:     trimEmptySystem(session.Messages),
			SystemPrompt: "",
			SessionID:    session.ID,
			OnDelta: func(d string) {
				// --json must stay machine-parseable: no streamed text on stdout.
				if !args.asJson {
					os.Stdout.WriteString(d)
				}
			},
		})
		if err != nil {
			return printFail(args.asJson, err)
		}
		text = res.Text
		usage = res.Usage
		session.Messages = append(session.Messages, wb.Message{Role: "assistant", Content: text})
		session.UpdatedAt = time.Now().UnixMilli()
		if err := wb.SaveSession(session); err != nil {
			fmt.Fprintf(os.Stderr, "警告: 会话保存失败: %v\n", err)
		}
	} else {
		runner := agent.NewRunner(args.approval)
		// RunTurn rebuilds the system prompt from runner.CustomSystem, so the
		// `-s/--system` value resolved in preparePrintSession has to be handed
		// over again; otherwise `-p --tools -s @sys.md` silently dropped it.
		if resolved, err := agent.ResolveSystemArg(args.systemPrompt); err == nil {
			runner.CustomSystem = resolved
		}
		events := make(chan agent.Event, 256)
		go runner.RunTurn(ctx, session, roots, events)
		for ev := range events {
			switch ev.Kind {
			case agent.EventTextDelta:
				if !args.asJson {
					os.Stdout.WriteString(ev.Delta)
				}
				text += ev.Delta
			case agent.EventThinkingDelta:
				if os.Getenv("WORKBUDDY_SHOW_REASONING") != "" {
					fmt.Fprint(os.Stderr, ev.Delta)
				}
			case agent.EventToolStart:
				fmt.Fprintf(os.Stderr, "[tool] %s\n", ev.Title)
			case agent.EventToolFinished:
				preview := ev.Result.Preview
				if preview == "" {
					preview = "ok"
				}
				fmt.Fprintf(os.Stderr, "[tool] done: %s\n", preview)
			case agent.EventToolPermission:
				// Non-interactive: approve once only when the caller opted into a
				// policy that allows it; otherwise deny with a hint.
				decision := agent.PermDeny
				if runner.Approval == agent.PolicyFullAuto || runner.Approval == agent.PolicyTurbo || runner.Approval == agent.PolicyAutoEdit {
					decision = agent.PermAllowOnce
				}
				if ev.Permission != nil {
					select {
					case ev.Permission.Reply <- decision:
					default:
					}
					if decision == agent.PermDeny {
						fmt.Fprintf(os.Stderr, "[tool] denied %s (非交互模式; 用 --approval full-auto/turbo 放行)\n", ev.ToolName)
					}
				}
			case agent.EventTurnError:
				if ev.Err != nil {
					return printFail(args.asJson, ev.Err)
				}
				exit = 1
			case agent.EventTurnCancelled:
				return printFail(args.asJson, fmt.Errorf("已取消"))
			case agent.EventTurnDone:
				usage = ev.Usage
			}
		}
	}

	if !args.asJson && !strings.HasSuffix(text, "\n") {
		os.Stdout.WriteString("\n")
	}
	if args.asJson {
		out := printResult{
			OK:        exit == 0,
			Text:      text,
			SessionID: session.ID,
			Model:     session.Model,
			Effort:    session.Effort,
			Tools:     args.printTools,
			Usage:     usage,
		}
		if exit != 0 {
			out.Error = "turn completed with errors"
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(out)
	}
	if os.Getenv("WORKBUDDY_PRINT_STATS") != "" {
		fmt.Fprintf(os.Stderr, "[stats] model=%s elapsed=%s session=%s\n",
			session.Model, time.Since(start).Round(time.Millisecond), session.ID)
	}
	return exit
}

func printFail(asJSON bool, err error) int {
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(printResult{OK: false, Error: err.Error()})
	} else {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
	}
	return 1
}
