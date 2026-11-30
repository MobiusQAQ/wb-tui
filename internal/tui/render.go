package tui

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/MobiusQAQ/wb-tui/internal/agent"
	"github.com/MobiusQAQ/wb-tui/internal/wb"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

func (m Model) View() string {
	if !m.ready {
		return "正在初始化 WorkBuddy TUI..."
	}
	if m.modal != modalNone {
		modalView := m.renderModal(m.width, m.height)
		return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, modalView)
	}

	var sections []string
	sections = append(sections, m.viewport.View())

	if m.pendingPerm != nil {
		sections = append(sections, m.renderPermissionBar())
	} else if m.popupMode != "" {
		sections = append(sections, m.renderPopup())
	} else {
		sections = append(sections, m.renderActivityLine())
	}

	boxStyle := m.theme.BoxBorder
	if m.composer.Focused() && m.pendingPerm == nil {
		boxStyle = m.theme.FocusBox
	}
	sections = append(sections, boxStyle.Width(m.width-2).Render(m.composer.View()))
	sections = append(sections, m.renderFooter())

	return strings.Join(sections, "\n")
}

// transcriptCache memoises the rendered blocks of every transcript item except
// the last one. Streaming only ever grows the final item, so its block is
// rebuilt each frame while the (potentially megabyte-sized) prefix is reused.
// Anything that mutates an older item bumps renderEpoch and invalidates it.
type transcriptCache struct {
	width        int
	showThinking bool
	verboseTools bool
	theme        string
	epoch        int
	n            int      // how many items are already in blocks
	blocks       []string // rendered blocks for items[0:n]
}

func (m *Model) renderTranscript() string {
	w := m.width - 2
	if w < 24 {
		w = 24
	}
	blocks := make([]string, 0, len(m.items)+1)
	blocks = append(blocks, m.renderBanner(w))

	c := &m.tcache
	valid := c.width == w &&
		c.showThinking == m.showThinking &&
		c.verboseTools == m.verboseTools &&
		c.theme == m.theme.Name &&
		c.epoch == m.renderEpoch &&
		c.n <= len(m.items)
	if !valid {
		c.width, c.showThinking, c.verboseTools = w, m.showThinking, m.verboseTools
		c.theme, c.epoch, c.n = m.theme.Name, m.renderEpoch, 0
		c.blocks = c.blocks[:0]
	}

	// Everything except the tail item is stable for this frame.
	stable := len(m.items) - 1
	if stable < 0 {
		stable = 0
	}
	next := c.n
	for ; next < stable; next++ {
		// A running tool renders a spinner: never freeze it into the cache.
		if m.items[next].Kind == itemTool && m.items[next].Status == toolRunning {
			break
		}
		c.blocks = append(c.blocks, m.renderItem(m.items[next], w))
	}
	c.n = next
	blocks = append(blocks, c.blocks...)
	if len(m.items) > 0 {
		if tail := m.renderItem(m.items[len(m.items)-1], w); tail != "" {
			blocks = append(blocks, tail)
		}
	}
	return strings.Join(blocks, "\n\n")
}

// renderItem renders one transcript entry. Empty string means "render nothing".
func (m *Model) renderItem(it transcriptItem, w int) string {
	switch it.Kind {
	case itemUser:
		wrapped := WrapText(it.Text, w-4)
		var uLines []string
		for idx, l := range strings.Split(wrapped, "\n") {
			prefix := m.theme.UserPrompt.Render("› ")
			if idx > 0 {
				prefix = "  "
			}
			uLines = append(uLines, prefix+m.theme.UserText.Render(l))
		}
		return strings.Join(uLines, "\n")

	case itemTool:
		return m.renderToolItem(it, w)

	case itemAssistant:
		var parts []string
		if it.Reasoning != "" {
			if m.showThinking {
				rw := w - 4
				wrapped := WrapText(strings.TrimSpace(it.Reasoning), rw)
				var tLines []string
				tLines = append(tLines, m.theme.Warning.Render("• 思考过程 (Ctrl+T 折叠)"))
				for _, l := range strings.Split(wrapped, "\n") {
					tLines = append(tLines, m.theme.Dim.Render("  │ ")+m.theme.Thinking.Render(l))
				}
				parts = append(parts, strings.Join(tLines, "\n"))
			} else {
				linesCount := strings.Count(it.Reasoning, "\n") + 1
				parts = append(parts, m.theme.Dim.Render(fmt.Sprintf("• 思考过程已折叠 (%d 行，按 Ctrl+T 展开)", linesCount)))
			}
		}
		if it.Text != "" {
			parts = append(parts, RenderMarkdown(it.Text, w, m.theme))
		}
		if len(parts) == 0 {
			return ""
		}
		return strings.Join(parts, "\n\n")

	case itemNotice:
		style := m.theme.Muted
		prefix := "• "
		if it.IsError {
			style = m.theme.Error
			prefix = "⚠ "
		}
		return style.Render(WrapText(prefix+it.Text, w))

	case itemShell:
		var out []string
		prompt := m.theme.Success.Render("$ ")
		out = append(out, prompt+m.theme.Accent.Render(it.Text))
		if it.Output != "" {
			outStyle := m.theme.Muted
			if it.Status == toolFailed || it.IsError {
				outStyle = m.theme.Error
			}
			for _, ln := range strings.Split(strings.TrimRight(it.Output, "\n"), "\n") {
				for _, wl := range strings.Split(WrapText(ln, w-2), "\n") {
					out = append(out, outStyle.Render(wl))
				}
			}
		}
		return strings.Join(out, "\n")
	}
	return ""
}

// invalidateRender drops the memoised prefix. Call it from anything that mutates
// an item older than the tail (tool result arriving, status change, replay).
func (m *Model) invalidateRender() {
	m.renderEpoch++
	m.tcache.n = 0
	m.tcache.blocks = m.tcache.blocks[:0]
}

// StatusInfo touches disk (auth.json + wbipc socket). The banner is rebuilt on
// every frame, so cache it briefly instead of hitting the filesystem per repaint.
var (
	statusCacheMu   sync.Mutex
	statusCacheInfo wb.StatusInfo
	statusCacheAt   time.Time
)

func cachedStatusInfo() wb.StatusInfo {
	statusCacheMu.Lock()
	defer statusCacheMu.Unlock()
	if !statusCacheAt.IsZero() && time.Since(statusCacheAt) < 2*time.Second {
		return statusCacheInfo
	}
	statusCacheInfo = wb.GetStatusInfo()
	statusCacheAt = time.Now()
	return statusCacheInfo
}

func (m *Model) renderBanner(w int) string {
	boxW := w
	if boxW > 92 {
		boxW = 92
	}
	innerW := boxW - 4

	info := cachedStatusInfo()
	authLabel := m.theme.Warning.Render("未登录 (/login)")
	if info.CLILoggedIn {
		who := info.AuthSource
		if info.Account != nil {
			if info.Account.Nickname != "" {
				who = info.Account.Nickname
			} else if info.Account.UID != "" {
				who = info.Account.UID
			}
		}
		authLabel = m.theme.Success.Render("✓ " + who)
	} else if info.DesktopWBIPCRunning {
		authLabel = m.theme.Success.Render("✓ 桌面端 WBIPC")
	}

	effortShow := ""
	if m.session.Effort != "" {
		effortShow = " (" + m.session.Effort + ")"
	}
	dirShow := m.wsInfo.Root
	if m.wsInfo.IsGitWorkspace {
		if m.wsInfo.Branch != "" {
			dirShow += " (git:" + m.wsInfo.Branch + ")"
		} else {
			dirShow += " (git)"
		}
	}

	lines := []string{
		m.theme.AccentBold.Render(">_ WorkBuddy TUI") + "  " + m.theme.Muted.Render("v"+wb.Version) + "  " + m.theme.Dim.Render("["+m.wsInfo.OS+"/"+m.wsInfo.Shell+"]"),
		"",
		WrapText(fmt.Sprintf("模型: %s%s    %s", m.session.Model, effortShow, m.theme.Dim.Render("/model · /effort")), innerW),
		WrapText(fmt.Sprintf("目录: %s", dirShow), innerW),
		WrapText(fmt.Sprintf("状态: %s    策略: %s (%s)    %s", authLabel, string(m.runner.Approval), m.session.Mode, m.theme.Dim.Render("/help")), innerW),
	}
	return m.theme.CardBorder.Width(boxW).Render(strings.Join(lines, "\n"))
}

func (m *Model) renderToolItem(it transcriptItem, w int) string {
	var icon string
	switch it.Status {
	case toolRunning:
		icon = m.spinner.View()
	case toolPending:
		icon = m.theme.Warning.Render("?")
	case toolDone:
		icon = m.theme.Success.Render("•")
	case toolFailed:
		icon = m.theme.Error.Render("✗")
	}
	head := fmt.Sprintf("%s %s", icon, lipgloss.NewStyle().Bold(true).Render(WrapText(it.Title, w-6)))
	if it.Preview != "" {
		head += "  " + m.theme.Muted.Render("("+it.Preview+")")
	}
	lines := []string{head}

	if it.Diff != nil && len(it.Diff.Lines) > 0 {
		limit := 8
		if m.verboseTools {
			limit = len(it.Diff.Lines)
		}
		for i, dl := range it.Diff.Lines {
			if i >= limit {
				lines = append(lines, m.theme.Dim.Render(fmt.Sprintf("  └ ... (+%d lines, Ctrl+O 展开)", len(it.Diff.Lines)-limit)))
				break
			}
			// Wrap first, style second: WrapText counts display columns with
			// runewidth, which counted the ANSI escape bytes of a pre-styled line
			// as printable and broke diff rows after a few characters.
			style := m.theme.Muted
			if strings.HasPrefix(dl, "+") {
				style = m.theme.DiffAdd
			} else if strings.HasPrefix(dl, "-") {
				style = m.theme.DiffDel
			}
			for _, wl := range strings.Split(WrapText(dl, w-4), "\n") {
				lines = append(lines, "  "+style.Render(wl))
			}
		}
	} else if it.Output != "" && (m.verboseTools || it.Status == toolFailed) {
		outLines := strings.Split(strings.TrimSpace(it.Output), "\n")
		limit := 6
		if m.verboseTools {
			limit = 30
		}
		for i, ol := range outLines {
			if i >= limit {
				lines = append(lines, m.theme.Dim.Render(fmt.Sprintf("  └ ... (%d more lines)", len(outLines)-limit)))
				break
			}
			lines = append(lines, m.theme.Dim.Render("  │ ")+m.theme.Muted.Render(WrapText(ol, w-6)))
		}
	}
	return strings.Join(lines, "\n")
}

func (m *Model) renderActivityLine() string {
	if m.shellMode {
		return " " + m.theme.Warning.Render("⚡ 命令模式：输入内容作为 shell 命令执行 · 回车/Esc 退出")
	}
	if m.busy {
		elapsed := int(time.Since(m.turnStartedAt).Seconds())
		msg := fmt.Sprintf(" %s 正在处理 (第 %d 轮 · %ds) · Esc 取消", m.spinner.View(), m.turnRound, elapsed)
		if len(m.queuedMessages) > 0 {
			msg += "   " + m.theme.Accent.Render(fmt.Sprintf("📥 排队 %d 条 (留空 Enter 插队)", len(m.queuedMessages)))
		}
		if !m.autoFollow {
			msg += "   " + m.theme.Accent.Render("↓ 有新内容 (PgDn)")
		}
		return m.theme.Muted.Render(msg)
	}
	if m.statusToast != "" {
		return " " + m.theme.Warning.Render(m.statusToast)
	}
	if len(m.queuedMessages) > 0 {
		return " " + m.theme.Accent.Render(fmt.Sprintf("📥 排队 %d 条 (Enter 发送)", len(m.queuedMessages)))
	}
	if len(m.pendingAttachments) > 0 {
		return " " + m.theme.Accent.Render("📎 待发送附件: "+strings.Join(m.pendingAttachments, ", ")+" (/attach clear)")
	}
	if !m.autoFollow {
		return " " + m.theme.Accent.Render("↓ 已暂停自动滚动 (PgDn 回到底部)")
	}
	return ""
}

func (m *Model) renderPermissionBar() string {
	p := m.pendingPerm
	w := m.width - 4
	if w < 30 {
		w = 30
	}
	var lines []string
	lines = append(lines, m.theme.Warning.Bold(true).Render("需要工具执行权限确认"))
	lines = append(lines, WrapText("工具: "+p.Title, w))
	if p.ToolName == "bash" && p.Args.Command != "" {
		lines = append(lines, m.theme.CodeBlock.Render(WrapText("命令: "+p.Args.Command, w)))
	}
	if p.Diff != nil && len(p.Diff.Lines) > 0 {
		maxPreview := 4
		if len(p.Diff.Lines) < maxPreview {
			maxPreview = len(p.Diff.Lines)
		}
		for i := 0; i < maxPreview; i++ {
			dl := p.Diff.Lines[i]
			if strings.HasPrefix(dl, "+") {
				lines = append(lines, m.theme.DiffAdd.Render(WrapText(dl, w)))
			} else if strings.HasPrefix(dl, "-") {
				lines = append(lines, m.theme.DiffDel.Render(WrapText(dl, w)))
			} else {
				lines = append(lines, m.theme.Muted.Render(WrapText(dl, w)))
			}
		}
	}
	lines = append(lines, m.theme.AccentBold.Render("[y]")+" 允许本次   "+m.theme.Success.Bold(true).Render("[a]")+" 本会话始终允许 "+p.ToolName+"   "+m.theme.Error.Bold(true).Render("[n]")+" 拒绝")
	return m.theme.PermBox.Width(m.width - 2).Render(strings.Join(lines, "\n"))
}

func formatTokenCount(n int) string {
	if n >= 1000 {
		return fmt.Sprintf("%.1fk", float64(n)/1000.0)
	}
	return fmt.Sprintf("%d", n)
}

func (m *Model) renderFooter() string {
	effort := ""
	if m.session.Effort != "" {
		effort = "(" + m.session.Effort + ")"
	}
	mouseStr := "mouse:on"
	if !m.mouseEnabled {
		mouseStr = "mouse:off"
	}
	tokPart := ""
	if m.session.Stats != nil && m.session.Stats.TotalTokens > 0 {
		prefix := ""
		if m.lastUsage != nil && m.lastUsage.Estimated {
			prefix = "~"
		}
		tokPart = " · tok:" + prefix + formatTokenCount(m.session.Stats.TotalTokens)
		// The real constraint is our own per-request budget, not the model window:
		// showing "3%" of a 1M window told the user nothing while requests were
		// being trimmed at 24k.
		if used := m.session.Stats.LastContextTokens; used > 0 && agent.ContextBudgetTokens > 0 {
			pct := (used * 100) / agent.ContextBudgetTokens
			tokPart += fmt.Sprintf(" (ctx %s/%s %d%% · 压@%s)",
				formatTokenCount(used), formatTokenCount(agent.ContextBudgetTokens), pct,
				formatTokenCount(agent.CompactThresholdPre()))
		}
	}
	left := fmt.Sprintf(" %s%s · %s · %s%s", m.session.Model, effort, m.session.Mode, string(m.runner.Approval), tokPart)
	right := fmt.Sprintf("%s · %s · Ctrl+M 鼠标 · /help ", m.wsInfo.Name, mouseStr)
	space := m.width - runewidth.StringWidth(left) - runewidth.StringWidth(right)
	if space < 1 {
		return m.theme.StatusBar.Render(truncateCols(left+" · "+right, m.width))
	}
	return m.theme.StatusBar.Render(left + strings.Repeat(" ", space) + right)
}

func truncateCols(s string, max int) string {
	if max <= 3 || runewidth.StringWidth(s) <= max {
		return s
	}
	var sb strings.Builder
	w := 0
	for _, r := range s {
		rw := runewidth.RuneWidth(r)
		if w+rw > max-1 {
			sb.WriteRune('…')
			break
		}
		sb.WriteRune(r)
		w += rw
	}
	return sb.String()
}
