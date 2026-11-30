package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/MobiusQAQ/wb-tui/internal/agent"
	"github.com/MobiusQAQ/wb-tui/internal/wb"
	tea "github.com/charmbracelet/bubbletea"
)

// queuedMessage holds a user message captured while the agent was busy.
type queuedMessage struct {
	raw         string
	attachments []string
}

func (m *Model) handleAgentEvent(ev agent.Event) {
	switch ev.Kind {
	case agent.EventRoundAdvance:
		m.turnRound = ev.Round
	case agent.EventThinkingDelta:
		// Streaming deltas arrive per token. Re-rendering the whole transcript on
		// each one made a long answer cost seconds of pure CPU and throttled the
		// stream itself; instead mark dirty and let the spinner tick paint (~10fps).
		m.appendAssistantDelta("", ev.Delta)
		m.renderDirty = true
		return
	case agent.EventTextDelta:
		m.appendAssistantDelta(ev.Delta, "")
		m.renderDirty = true
		return
	case agent.EventToolStart:
		m.items = append(m.items, transcriptItem{
			Kind:     itemTool,
			ToolID:   ev.ToolCallID,
			ToolName: ev.ToolName,
			Title:    ev.Title,
			Status:   toolRunning,
		})
	case agent.EventToolPermission:
		// The permission bar must be visible and explicitly answered: a panel
		// left open on top of it hid the request while Enter still granted it.
		if m.modal != modalNone {
			m.closeModal()
			m.statusToast = "工具需要确认，已关闭面板"
		}
		m.pendingPerm = ev.Permission
		for i := len(m.items) - 1; i >= 0; i-- {
			if m.items[i].Kind == itemTool && m.items[i].ToolID == ev.ToolCallID {
				m.items[i].Status = toolPending
				break
			}
		}
		m.resizeComponents()
	case agent.EventToolFinished:
		m.invalidateRender()
		if m.pendingPerm != nil && m.pendingPerm.ToolCallID == ev.ToolCallID {
			m.pendingPerm = nil
			m.resizeComponents()
		}
		for i := len(m.items) - 1; i >= 0; i-- {
			if m.items[i].Kind == itemTool && m.items[i].ToolID == ev.ToolCallID {
				if ev.Result.Err != nil && ev.Result.Preview == "Rejected by user" {
					m.items[i].Status = toolFailed
				} else if ev.Result.Err != nil {
					m.items[i].Status = toolFailed
				} else {
					m.items[i].Status = toolDone
				}
				m.items[i].Preview = ev.Result.Preview
				m.items[i].Output = ev.Result.Output
				m.items[i].Diff = ev.Result.Diff
				break
			}
		}
	case agent.EventTurnDone:
		m.busy = false
		m.pendingPerm = nil
		if ev.Usage != nil {
			m.lastUsage = ev.Usage
		}
	case agent.EventTurnCancelled:
		m.busy = false
		m.pendingPerm = nil
		m.sealRunningTools(toolFailed, "已取消")
		m.addNotice("已取消当前轮次", false)
	case agent.EventTurnError:
		m.busy = false
		m.pendingPerm = nil
		m.sealRunningTools(toolFailed, "已中断")
		m.addNotice(fmt.Sprintf("请求出错: %v", ev.Err), true)
	case agent.EventAutoCompacted:
		if ev.Compact != nil {
			m.addNotice(fmt.Sprintf("✓ 上下文自动压缩：%d → %d 条消息，约 %s → %s tokens",
				ev.Compact.OldCount, ev.Compact.NewCount,
				formatTokenCount(ev.Compact.OldTokens), formatTokenCount(ev.Compact.NewTokens)), false)
		}
	}
	m.renderDirty = false
	m.refreshViewport()
}

func (m *Model) appendAssistantDelta(textDelta, reasonDelta string) {
	if len(m.items) > 0 && m.items[len(m.items)-1].Kind == itemAssistant {
		last := &m.items[len(m.items)-1]
		last.Text += textDelta
		last.Reasoning += reasonDelta
		return
	}
	m.items = append(m.items, transcriptItem{
		Kind:      itemAssistant,
		Text:      textDelta,
		Reasoning: reasonDelta,
	})
}

// sealRunningTools finalises tool cards that never received EventToolFinished
// because the turn was cancelled or failed: without it the spinner kept turning
// forever on a turn that was over.
func (m *Model) sealRunningTools(status toolStatus, note string) {
	m.invalidateRender()
	for i := range m.items {
		if m.items[i].Kind == itemTool && m.items[i].Status == toolRunning {
			m.items[i].Status = status
			if note != "" {
				m.items[i].Preview = note
			}
		}
	}
}

func (m *Model) addNotice(text string, isErr bool) {
	m.items = append(m.items, transcriptItem{
		Kind:    itemNotice,
		Text:    text,
		IsError: isErr,
	})
	m.refreshViewport()
}

func (m *Model) saveConfig() {
	showT := m.showThinking
	verbT := m.verboseTools
	mouseE := m.mouseEnabled
	_ = wb.SaveTUIConfig(wb.TUIConfig{
		Model:        m.session.Model,
		Effort:       m.session.Effort,
		Approval:     string(m.runner.Approval),
		Mode:         m.session.Mode,
		Theme:        m.theme.Name,
		ShowThinking: &showT,
		VerboseTools: &verbT,
		MouseEnabled: &mouseE,

		ContextBudgetTokens:        agent.ContextBudgetTokens,
		AutoCompactThresholdTokens: agent.AutoCompactThresholdTokens,
	})
}

func (m *Model) currentModelSupportsImages() bool {
	for _, mod := range m.models {
		if mod.ID == m.session.Model {
			return mod.SupportsImages
		}
	}
	lower := strings.ToLower(m.session.Model)
	return strings.Contains(lower, "5v") || strings.Contains(lower, "vision") || strings.Contains(lower, "-vl")
}

func (m *Model) switchModel(idOrAlias string) {
	id := wb.ResolveModelAlias(idOrAlias)
	if id == "" {
		return
	}
	m.session.Model = id
	m.session.Effort = wb.ReconcileEffort(id, m.session.Effort)
	m.saveConfig()
	msg := "已切换模型: " + id
	if m.session.Effort != "" {
		msg += " (思考深度: " + m.session.Effort + ")"
	}
	m.addNotice(msg, false)
}

func (m *Model) submitComposer() tea.Cmd {
	raw := strings.TrimSpace(m.composer.Value())

	// In persistent shell mode every line is a shell command. A blank
	// line or a lone '!' leaves the mode.
	if m.shellMode {
		m.composer.Reset()
		m.popupMode = ""
		m.historyIdx = -1
		m.resizeComponents()
		if raw == "" || raw == "!" {
			m.shellMode = false
			m.composer.Placeholder = "输入消息，/ 查看命令，@ 引用工作区文件 (Enter 发送 · Ctrl+J 换行)..."
			m.addNotice("已退出命令模式", false)
			return nil
		}
		return m.runShellCommand(raw)
	}

	// Empty input + queued messages + busy => cut in line: cancel the current
	// turn and fire the queued messages as soon as it ends.
	if raw == "" {
		if len(m.queuedMessages) == 0 {
			return nil
		}
		return m.insertQueued()
	}

	// Check credentials before clearing the composer: the old order reset the
	// input first, so an unauthenticated Enter wiped the whole prompt (and the
	// ↑ history never saw it either) and the only feedback was a notice.
	if !strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "!") &&
		!wb.HasAuth() && !wb.HasWBIPC() {
		m.addNotice("尚未登录 WorkBuddy：请先 /login（输入已保留）", true)
		return nil
	}

	m.composer.Reset()
	m.popupMode = ""
	m.historyIdx = -1
	m.resizeComponents()

	if strings.HasPrefix(raw, "/") {
		return m.runSlashCommand(raw)
	}

	// "!" shell mode / "!command" one-shot (Claude Code style).
	// A lone "!" toggles persistent shell mode; "!command" runs once.
	if strings.HasPrefix(raw, "!") {
		cmdText := strings.TrimSpace(strings.TrimPrefix(raw, "!"))
		if cmdText == "" {
			m.shellMode = true
			m.popupMode = ""
			m.composer.Placeholder = "输入 shell 命令（回车执行 · 单 ! / 空行 / Esc 退出）..."
			m.addNotice("已进入命令模式：输入内容将作为 shell 命令执行（直接回车或 Esc 退出）", false)
			return nil
		}
		return m.runShellCommand(cmdText)
	}

	// Busy with real content: queue it instead of dropping it.
	if m.busy {
		m.queuedMessages = append(m.queuedMessages, queuedMessage{
			raw:         raw,
			attachments: append([]string(nil), m.pendingAttachments...),
		})
		m.pendingAttachments = nil
		// Arm the flush immediately: queued messages go out when this turn ends.
		// Empty-Enter insert still cancels early to make that happen sooner.
		m.queueFlushPending = true
		m.addNotice(fmt.Sprintf("已排队第 %d 条消息；本轮结束后自动发送（留空 Enter 可立即插队）", len(m.queuedMessages)), false)
		return nil
	}

	return m.startTurn(raw, m.pendingAttachments)
}

// insertQueued cancels the running turn (if any) and arms a flush that fires
// once the cancelled/done event arrives. Draining at the event boundary avoids
// a race where the old turn's EventTurnCancelled resets busy=false after the
// new turn has begun.
func (m *Model) insertQueued() tea.Cmd {
	if len(m.queuedMessages) == 0 {
		return nil
	}
	if m.busy {
		m.queueFlushPending = true
		m.cancelTurn()
		m.addNotice(fmt.Sprintf("插队：当前轮已取消，随后发送 %d 条排队消息", len(m.queuedMessages)), false)
		return nil
	}
	return m.flushQueuedNow()
}

// maybeFlushQueued is called after every agent event. It launches the queued
// turn only when a flush was armed and the previous turn has really ended.
func (m *Model) maybeFlushQueued() tea.Cmd {
	if !m.queueFlushPending || m.busy {
		return nil
	}
	if len(m.queuedMessages) == 0 {
		m.queueFlushPending = false
		return nil
	}
	return m.flushQueuedNow()
}

// flushQueuedNow drains all queued messages. Multiple queued entries are
// joined into one user message so attachments/text stay in order.
func (m *Model) flushQueuedNow() tea.Cmd {
	m.queueFlushPending = false
	if len(m.queuedMessages) == 0 {
		return nil
	}
	var texts []string
	var atts []string
	for _, q := range m.queuedMessages {
		texts = append(texts, q.raw)
		atts = append(atts, q.attachments...)
	}
	m.queuedMessages = nil
	return m.startTurn(strings.Join(texts, "\n\n"), append(atts, m.pendingAttachments...))
}

// runShellCommand runs a shell command locally without touching the agent turn.
// A placeholder item is appended immediately; handleShellFinished fills it in.
func (m *Model) runShellCommand(command string) tea.Cmd {
	m.shellSeq++
	id := m.shellSeq
	m.items = append(m.items, transcriptItem{
		Kind:   itemShell,
		Text:   command,
		Output: "执行中…",
		Status: toolRunning,
		ToolID: fmt.Sprintf("shell-%d", id),
	})
	if m.shellItems == nil {
		m.shellItems = map[int]int{}
	}
	m.shellItems[id] = len(m.items) - 1
	m.autoFollow = true
	m.refreshViewport()
	roots := append([]string(nil), m.roots...)
	return func() tea.Msg {
		out, err := agent.RunShellCommand(roots, command)
		return shellFinishedMsg{seq: id, command: command, output: out, err: err}
	}
}

// handleShellFinished fills the shell item that produced this result. Matching
// on the command text instead of the sequence number mixed up the output of two
// identical commands running concurrently (or the same command twice in a row).
func (m *Model) handleShellFinished(msg shellFinishedMsg) {
	idx, ok := m.shellItems[msg.seq]
	if !ok || idx < 0 || idx >= len(m.items) {
		return
	}
	delete(m.shellItems, msg.seq)
	it := &m.items[idx]
	if it.Kind != itemShell {
		return
	}
	it.Output = msg.output
	if msg.err != nil {
		it.Status = toolFailed
	} else {
		it.Status = toolDone
	}
	m.refreshViewport()
}

// startTurn actually sends a user message and starts a RunTurn goroutine.
func (m *Model) startTurn(raw string, attachments []string) tea.Cmd {
	if !wb.HasAuth() && !wb.HasWBIPC() {
		m.addNotice("尚未登录 WorkBuddy 且未检测到桌面端 WBIPC，请先执行 /login 登录。", true)
		return nil
	}

	m.pendingAttachments = nil
	m.history = append(m.history, raw)
	contentPayload, attachedNotes, attachWarnings := ResolveAttachments(raw, attachments, m.roots, m.currentModelSupportsImages())
	for _, w := range attachWarnings {
		m.addNotice(w, true)
	}

	if m.session.Title == "" {
		r := []rune(raw)
		if len(r) > 48 {
			m.session.Title = string(r[:48])
		} else {
			m.session.Title = raw
		}
	}
	m.session.Messages = append(m.session.Messages, wb.Message{
		Role:    "user",
		Content: contentPayload,
	})
	m.session.UpdatedAt = time.Now().UnixMilli()
	if err := wb.SaveSession(m.session); err != nil {
		m.addNotice(fmt.Sprintf("保存会话失败: %v", err), true)
	}

	displayText := raw
	if len(attachedNotes) > 0 {
		displayText += "\n[附件: " + strings.Join(attachedNotes, ", ") + "]"
	}
	m.items = append(m.items, transcriptItem{Kind: itemUser, Text: displayText})
	m.autoFollow = true
	m.busy = true
	m.turnRound = 1
	m.turnStartedAt = time.Now()
	m.refreshViewport()

	ctx, cancel := context.WithCancel(context.Background())
	m.turnCancel = cancel
	ch := make(chan agent.Event, 64)
	m.turnEvents = ch

	go m.runner.RunTurn(ctx, m.session, m.roots, ch)
	return waitForAgentEvent(ch)
}

func (m *Model) runSlashCommand(input string) tea.Cmd {
	fields := strings.Fields(strings.TrimSpace(input))
	if len(fields) == 0 {
		return nil
	}
	cmd := strings.ToLower(fields[0])
	arg := ""
	if len(fields) > 1 {
		arg = strings.Join(fields[1:], " ")
	}

	switch cmd {
	case "/quit", "/exit", "/q":
		return tea.Quit
	case "/help", "/?":
		m.modal = modalHelp
		return nil
	case "/clear":
		m.items = nil
		m.refreshViewport()
		return nil
	case "/new":
		if m.busy {
			m.addNotice("当前有任务正在执行：先按 Esc 取消并等它停下，再 /new", true)
			return nil
		}
		m.session = &wb.Session{
			ID:        wb.CreateSessionID(),
			Cwd:       m.wsInfo.Root,
			Roots:     m.roots,
			Model:     m.session.Model,
			Effort:    m.session.Effort,
			Mode:      m.session.Mode,
			CreatedAt: time.Now().UnixMilli(),
			UpdatedAt: time.Now().UnixMilli(),
		}
		m.runner.ResetSessionApprovals()
		m.items = nil
		m.addNotice("已开启新会话: "+m.session.ID, false)
		return nil
	case "/thinking":
		m.showThinking = !m.showThinking
		m.saveConfig()
		state := "展开"
		if !m.showThinking {
			state = "折叠"
		}
		m.addNotice("思考过程显示: "+state, false)
		return nil
	case "/tools":
		m.verboseTools = !m.verboseTools
		m.saveConfig()
		state := "详细"
		if !m.verboseTools {
			state = "精简"
		}
		m.addNotice("工具输出模式: "+state, false)
		return nil
	case "/mouse":
		m.mouseEnabled = !m.mouseEnabled
		m.viewport.MouseWheelEnabled = m.mouseEnabled
		m.saveConfig()
		if m.mouseEnabled {
			m.addNotice("已开启鼠标滚轮捕获", false)
			return tea.EnableMouseCellMotion
		}
		m.addNotice("已关闭鼠标捕获（可直接用 SSH 终端划词复制）", false)
		return tea.DisableMouse
	case "/theme":
		next := "light"
		if m.theme.Name == "light" {
			next = "dark"
		}
		m.theme = BuildTheme(next)
		m.spinner.Style = m.theme.Accent
		m.saveConfig()
		m.addNotice("已切换主题: "+next, false)
		return nil
	case "/attach":
		if arg == "" {
			if len(m.pendingAttachments) == 0 {
				m.addNotice("用法: /attach <文件路径> 或直接输入 @文件名；当前无待发送附件", false)
			} else {
				m.addNotice("待发送附件: "+strings.Join(m.pendingAttachments, ", ")+"（输入 /attach clear 清空）", false)
			}
			return nil
		}
		if strings.EqualFold(arg, "clear") {
			m.pendingAttachments = nil
			m.addNotice("已清空待发送附件", false)
			return nil
		}
		abs := agent.PathWithinRoots(m.roots, arg)
		if abs == "" {
			m.addNotice("拒绝附加工作区之外的文件: "+arg, true)
			return nil
		}
		if blocked, reason := agent.IsSensitivePath(abs); blocked {
			m.addNotice(reason, true)
			return nil
		}
		m.pendingAttachments = append(m.pendingAttachments, arg)
		m.addNotice("已附加到下条消息: "+arg, false)
		return nil
	case "/diff":
		overview := agent.GitDiffOverview(m.wsInfo.Root)
		snapCount := m.runner.SnapshotCount()
		if snapCount > 0 {
			overview += fmt.Sprintf("\n\n本会话可 /undo 回滚的写入操作: %d 次", snapCount)
		}
		m.addNotice(overview, false)
		return nil
	case "/undo":
		msg, err := m.runner.UndoLastEdit()
		if err != nil {
			m.addNotice(err.Error(), true)
			return nil
		}
		m.addNotice("✓ "+msg, false)
		return nil
	case "/budget":
		if arg == "" {
			m.addNotice(fmt.Sprintf("预算 %s/请求 · 条数上限 %d · 模型窗口 %s · 压缩阈值 轮前 %s / 轮中 %s；用法 /budget 16000、/budget off",
				formatTokenCount(agent.ContextBudgetTokens), agent.EffectiveMsgWindow(), formatTokenCount(agent.ModelWindowTokens),
				formatTokenCount(agent.CompactThresholdPre()), formatTokenCount(agent.CompactThresholdMid())), false)
			return nil
		}
		if strings.EqualFold(arg, "off") || arg == "0" {
			agent.ContextBudgetTokens = 0
			m.saveConfig()
			m.addNotice("已关闭上下文预算（会发送完整历史，长会话容易超窗）", true)
			return nil
		}
		n, err := strconv.Atoi(strings.TrimSpace(arg))
		if err != nil || n < 2000 || n > 400000 {
			m.addNotice("预算需为 2000–400000 之间的整数，或 off 关闭", true)
			return nil
		}
		agent.ContextBudgetTokens = n
		if agent.AutoCompactThresholdTokens > n*2 {
			agent.AutoCompactThresholdTokens = n * 2
		}
		m.saveConfig()
		m.addNotice(fmt.Sprintf("上下文预算 %s → 压缩阈值 轮前 %s / 轮中 %s",
			formatTokenCount(agent.ContextBudgetTokens),
			formatTokenCount(agent.CompactThresholdPre()), formatTokenCount(agent.CompactThresholdMid())), false)
		return nil
	case "/compact", "/compress":
		if m.busy {
			m.addNotice("当前有任务正在执行，请稍后再试", true)
			return nil
		}
		if m.session == nil || len(m.session.Messages) < 4 {
			m.addNotice("当前会话较短（少于 4 条消息），无需压缩上下文", false)
			return nil
		}
		m.busy = true
		m.turnStartedAt = time.Now()
		m.turnRound = 0
		m.addNotice("正在压缩历史上下文...", false)
		return m.runCompactCmd()
	case "/model", "/m":
		if arg != "" {
			m.switchModel(arg)
			m.syncModelWindow()
			return nil
		}
		m.modal = modalModel
		m.modalFilter = ""
		m.modalIdx = 0
		for i, mod := range m.models {
			if mod.ID == m.session.Model {
				m.modalIdx = i
				break
			}
		}
		return fetchModelsCmd()
	case "/effort", "/reasoning":
		if arg != "" {
			parsed, ok := wb.ParseEffort(arg)
			if !ok {
				m.addNotice("思考等级只能是 minimal, low, medium, high, xhigh, max 或 off", true)
				return nil
			}
			eff, errMsg := wb.ResolveEffort(m.session.Model, parsed)
			if errMsg != "" {
				m.addNotice(errMsg, true)
				return nil
			}
			m.session.Effort = eff
			m.saveConfig()
			m.addNotice("思考深度已设为: "+eff, false)
			return nil
		}
		m.modal = modalEffort
		m.modalIdx = 0
		for i, c := range wb.EffortChoices(m.session.Model) {
			if c.Value == m.session.Effort {
				m.modalIdx = i
				break
			}
		}
		return nil
	case "/approval":
		if arg != "" {
			switch agent.ApprovalPolicy(strings.ToLower(arg)) {
			case agent.PolicyAsk, agent.PolicyAutoEdit, agent.PolicyFullAuto, agent.PolicyTurbo, agent.PolicyStrict:
				m.runner.SetPolicy(agent.ApprovalPolicy(strings.ToLower(arg)))
				m.saveConfig()
				m.addNotice("工具审批策略已设为: "+strings.ToLower(arg), false)
			default:
				m.addNotice("未知审批策略: "+arg+"（可选 ask / auto-edit / full-auto / turbo / strict）", true)
			}
			return nil
		}
		m.modal = modalApproval
		m.modalIdx = 0
		for i, o := range approvalOptions {
			if o.Policy == m.runner.Approval {
				m.modalIdx = i
				break
			}
		}
		return nil
	case "/mode":
		if arg != "" {
			l := strings.ToLower(arg)
			if l == "default" || l == "plan" {
				m.session.Mode = l
				m.saveConfig()
				m.addNotice("运行模式已设为: "+l, false)
			} else {
				m.addNotice("未知模式: "+arg+"（可选 default / plan）", true)
			}
			return nil
		}
		m.modal = modalMode
		m.modalIdx = 0
		if m.session.Mode == "plan" {
			m.modalIdx = 1
		}
		return nil
	case "/sessions", "/resume", "/r":
		if m.busy {
			m.addNotice("当前有任务正在执行：先按 Esc 取消再切换会话", true)
			return nil
		}
		if arg != "" {
			s, err := wb.LoadSession(arg)
			if err != nil {
				m.addNotice(err.Error(), true)
				return nil
			}
			if s == nil {
				m.addNotice("找不到会话: "+arg, true)
				return nil
			}
			m.session = s
			if len(m.roots) > 0 {
				m.session.Cwd = m.roots[0]
				m.session.Roots = m.roots
			}
			m.replaySession(s)
			m.addNotice(fmt.Sprintf("已恢复会话 %s (%d 条消息)", s.ID, len(s.Messages)), false)
			return nil
		}
		m.sessionsList = wb.ListSessions()
		m.modal = modalSessions
		m.modalIdx = 0
		return nil
	case "/login":
		if arg != "" {
			sess, err := wb.LoginWithAPIKey(arg)
			if err != nil {
				m.addNotice("登录失败: "+err.Error(), true)
				return nil
			}
			m.addNotice("✓ API Key 登录成功: "+sess.Account.UID, false)
			return fetchModelsCmd()
		}
		m.modal = modalLogin
		m.loginStage = loginMenu
		m.loginAuthURL = ""
		m.loginAPIKey = ""
		m.loginErr = ""
		m.modalIdx = 0
		return nil
	case "/logout":
		had, _, removalErr := wb.Logout(context.Background())
		if removalErr != nil {
			m.addNotice("退出登录失败: "+removalErr.Error(), true)
		} else if !had {
			m.addNotice("当前未登录 CLI 会话", false)
		} else {
			m.addNotice("已退出登录并清除本地 CLI 凭据", false)
		}
		return nil
	case "/status":
		info := wb.GetStatusInfo()
		who := "未登录"
		if info.CLILoggedIn {
			who = info.AuthSource
			if info.Account != nil {
				if info.Account.Nickname != "" {
					who = info.Account.Nickname + " (" + info.AuthSource + ")"
				} else if info.Account.UID != "" {
					who = info.Account.UID + " (" + info.AuthSource + ")"
				}
			}
		}
		ipc := "未运行"
		if info.DesktopWBIPCRunning {
			ipc = "运行中"
		}
		usageStr := "暂无"
		if m.session.Stats != nil && m.session.Stats.TotalTokens > 0 {
			usageStr = fmt.Sprintf("输入 %d · 输出 %d · 合计 %d tokens (%d 轮)",
				m.session.Stats.PromptTokens, m.session.Stats.CompletionTokens, m.session.Stats.TotalTokens, m.session.Stats.Turns)
		}
		extraSys := "无"
		if extra := agent.ExtraSystemPrompt(m.runner.CustomSystem); extra != "" {
			extraSys = fmt.Sprintf("已注入 (%d 字符)", len([]rune(extra)))
		}
		m.addNotice(fmt.Sprintf("账号: %s\n接口: %s\n凭据: %s\n配置: %s\n桌面端 WBIPC: %s\n模型来源: %s\n扩展系统提示: %s\n会话用量: %s",
			who, info.Endpoint, info.AuthFile, wb.ConfigFilePath(), ipc, m.modelsSource, extraSys, usageStr), false)
		return nil
	default:
		m.addNotice("未知命令: "+cmd+"（输入 /help 查看所有命令）", true)
		return nil
	}
}
