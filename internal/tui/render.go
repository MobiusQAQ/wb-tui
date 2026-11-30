package tui

import (
	"fmt"
	"strings"
	"time"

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

func (m *Model) renderTranscript() string {
	w := m.width - 2
	if w < 24 {
		w = 24
	}
	var blocks []string
	blocks = append(blocks, m.renderBanner(w))

	for _, it := range m.items {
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
			blocks = append(blocks, strings.Join(uLines, "\n"))

		case itemTool:
			blocks = append(blocks, m.renderToolItem(it, w))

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
			if len(parts) > 0 {
				blocks = append(blocks, strings.Join(parts, "\n\n"))
			}

		case itemNotice:
			style := m.theme.Muted
			prefix := "• "
			if it.IsError {
				style = m.theme.Error
				prefix = "⚠ "
			}
			blocks = append(blocks, style.Render(WrapText(prefix+it.Text, w)))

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
			blocks = append(blocks, strings.Join(out, "\n"))
		}
	}
	return strings.Join(blocks, "\n\n")
}

func (m *Model) renderBanner(w int) string {
	boxW := w
	if boxW > 92 {
		boxW = 92
	}
	innerW := boxW - 4

	info := wb.GetStatusInfo()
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
		if m.session.Stats.LastContextTokens > 0 {
			for _, mod := range m.models {
				if mod.ID == m.session.Model && mod.MaxInputTokens > 0 {
					pct := (m.session.Stats.LastContextTokens * 100) / mod.MaxInputTokens
					tokPart += fmt.Sprintf(" (ctx %d%%)", pct)
					break
				}
			}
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
