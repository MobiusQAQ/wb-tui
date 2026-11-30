package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/MobiusQAQ/wb-tui/internal/agent"
	"github.com/MobiusQAQ/wb-tui/internal/wb"
	"github.com/charmbracelet/lipgloss"
)

type modalKind int

const (
	modalNone modalKind = iota
	modalModel
	modalEffort
	modalSessions
	modalApproval
	modalMode
	modalLogin
	modalHelp
)

type loginStage int

const (
	loginMenu loginStage = iota
	loginBrowserPolling
	loginAPIKeyInput
)

func (m *Model) filteredModels() []wb.ModelInfo {
	q := strings.ToLower(strings.TrimSpace(m.modalFilter))
	aliasMap := wb.ReverseAliasMap()
	var out []wb.ModelInfo
	for _, mod := range m.models {
		if q == "" {
			out = append(out, mod)
			continue
		}
		if strings.Contains(strings.ToLower(mod.ID), q) ||
			strings.Contains(strings.ToLower(mod.Name), q) {
			out = append(out, mod)
			continue
		}
		for _, a := range aliasMap[mod.ID] {
			if strings.Contains(strings.ToLower(a), q) {
				out = append(out, mod)
				break
			}
		}
	}
	return out
}

func (m *Model) renderModal(maxW, maxH int) string {
	boxW := maxW - 6
	if boxW > 88 {
		boxW = 88
	}
	if boxW < 40 {
		boxW = 40
	}
	innerW := boxW - 6

	switch m.modal {
	case modalModel:
		return m.renderModelModal(boxW, innerW, maxH)
	case modalEffort:
		return m.renderEffortModal(boxW, innerW)
	case modalSessions:
		return m.renderSessionsModal(boxW, innerW, maxH)
	case modalApproval:
		return m.renderApprovalModal(boxW, innerW)
	case modalMode:
		return m.renderModeModal(boxW, innerW)
	case modalLogin:
		return m.renderLoginModal(boxW, innerW)
	case modalHelp:
		return m.renderHelpModal(boxW, innerW)
	default:
		return ""
	}
}

func (m *Model) renderModelModal(boxW, innerW, maxH int) string {
	var lines []string
	lines = append(lines, m.theme.AccentBold.Render("选择模型 (/model)"))
	filterShow := m.modalFilter
	if filterShow == "" {
		filterShow = m.theme.Dim.Render("输入关键字过滤 (ID / 名称 / 别名)...")
	} else {
		filterShow = m.theme.UserText.Render(filterShow)
	}
	lines = append(lines, m.theme.Muted.Render("搜索: ")+filterShow)
	lines = append(lines, m.theme.Dim.Render(strings.Repeat("─", innerW)))

	items := m.filteredModels()
	aliasMap := wb.ReverseAliasMap()
	visible := maxH - 12
	if visible < 5 {
		visible = 5
	}
	if visible > 16 {
		visible = 16
	}
	if len(items) == 0 {
		lines = append(lines, m.theme.Warning.Render("  没有匹配的模型"))
	} else {
		start := 0
		if m.modalIdx >= visible {
			start = m.modalIdx - visible + 1
		}
		end := start + visible
		if end > len(items) {
			end = len(items)
		}
		for i := start; i < end; i++ {
			mod := items[i]
			cursor := "  "
			if i == m.modalIdx {
				cursor = m.theme.AccentBold.Render("› ")
			}
			activeMark := " "
			if mod.ID == m.session.Model {
				activeMark = m.theme.Success.Render("●")
			}
			var meta []string
			if mod.Name != "" && mod.Name != mod.ID {
				meta = append(meta, mod.Name)
			}
			if aliases := aliasMap[mod.ID]; len(aliases) > 0 {
				meta = append(meta, "简写:"+strings.Join(aliases, ","))
			}
			var caps []string
			if mod.SupportsReasoning {
				caps = append(caps, "推理")
			}
			if mod.SupportsImages {
				caps = append(caps, "视觉")
			}
			if mod.SupportsToolCall {
				caps = append(caps, "工具")
			}
			if len(caps) > 0 {
				meta = append(meta, strings.Join(caps, "/"))
			}
			if mod.Credits != "" {
				meta = append(meta, "["+mod.Credits+"]")
			}
			row := fmt.Sprintf("%s%s %s", cursor, activeMark, mod.ID)
			if len(meta) > 0 {
				row += "  " + m.theme.Muted.Render(strings.Join(meta, " · "))
			}
			if i == m.modalIdx {
				row = lipgloss.NewStyle().Bold(true).Render(row)
			}
			lines = append(lines, WrapText(row, innerW))
		}
	}
	lines = append(lines, m.theme.Dim.Render(strings.Repeat("─", innerW)))
	lines = append(lines, m.theme.Muted.Render("↑/↓ 选择 · Enter 确认 · Ctrl+R 刷新列表 · Esc 关闭"))
	return m.theme.ModalBox.Width(boxW).Render(strings.Join(lines, "\n"))
}

func (m *Model) renderEffortModal(boxW, innerW int) string {
	var lines []string
	lines = append(lines, m.theme.AccentBold.Render("思考深度 (/effort) — "+m.session.Model))
	lines = append(lines, m.theme.Dim.Render(strings.Repeat("─", innerW)))
	choices := wb.EffortChoices(m.session.Model)
	if len(choices) == 0 {
		lines = append(lines, m.theme.Warning.Render("  当前模型不支持思考深度调节"))
	} else {
		for i, c := range choices {
			cursor := "  "
			if i == m.modalIdx {
				cursor = m.theme.AccentBold.Render("› ")
			}
			mark := " "
			if c.Value == m.session.Effort {
				mark = m.theme.Success.Render("●")
			}
			lines = append(lines, fmt.Sprintf("%s%s %-8s  %s", cursor, mark, c.Value, m.theme.Muted.Render(c.Name)))
		}
	}
	lines = append(lines, m.theme.Dim.Render(strings.Repeat("─", innerW)))
	lines = append(lines, m.theme.Muted.Render("↑/↓ 选择 · Enter 确认 · Esc 关闭"))
	return m.theme.ModalBox.Width(boxW).Render(strings.Join(lines, "\n"))
}

func (m *Model) renderSessionsModal(boxW, innerW, maxH int) string {
	var lines []string
	lines = append(lines, m.theme.AccentBold.Render("历史会话 (/sessions)"))
	lines = append(lines, m.theme.Dim.Render(strings.Repeat("─", innerW)))
	visible := maxH - 12
	if visible < 4 {
		visible = 4
	}
	if visible > 12 {
		visible = 12
	}
	if len(m.sessionsList) == 0 {
		lines = append(lines, m.theme.Muted.Render("  还没有保存的会话"))
	} else {
		start := 0
		if m.modalIdx >= visible {
			start = m.modalIdx - visible + 1
		}
		end := start + visible
		if end > len(m.sessionsList) {
			end = len(m.sessionsList)
		}
		for i := start; i < end; i++ {
			s := m.sessionsList[i]
			cursor := "  "
			if i == m.modalIdx {
				cursor = m.theme.AccentBold.Render("› ")
			}
			mark := " "
			if s.ID == m.session.ID {
				mark = m.theme.Success.Render("●")
			}
			when := "-"
			if s.UpdatedAt > 0 {
				when = time.UnixMilli(s.UpdatedAt).Local().Format("01-02 15:04")
			}
			title := s.Title
			if title == "" {
				title = "(无标题)"
			}
			row := fmt.Sprintf("%s%s %s  %s  %s", cursor, mark, s.ID, m.theme.Muted.Render(when), title)
			sub := fmt.Sprintf("      %s · %d msgs · %s", s.Model, len(s.Messages), s.Cwd)
			lines = append(lines, WrapText(row, innerW))
			lines = append(lines, m.theme.Dim.Render(WrapText(sub, innerW)))
		}
	}
	lines = append(lines, m.theme.Dim.Render(strings.Repeat("─", innerW)))
	lines = append(lines, m.theme.Muted.Render("↑/↓ 选择 · Enter 恢复会话 · Esc 关闭"))
	return m.theme.ModalBox.Width(boxW).Render(strings.Join(lines, "\n"))
}

type policyOption struct {
	Policy agent.ApprovalPolicy
	Desc   string
}

var approvalOptions = []policyOption{
	{agent.PolicyAsk, "ask — 自动读/列目录，写入文件与执行命令前询问 (推荐)"},
	{agent.PolicyAutoEdit, "auto-edit — 自动读写文件，仅执行命令前询问"},
	{agent.PolicyFullAuto, "full-auto — 工作区内所有工具自动放行（谨慎）"},
	{agent.PolicyTurbo, "turbo — 同意所有命令，越过工作区边界读写任意路径（最激进）"},
	{agent.PolicyStrict, "strict — 读取、写入、执行命令均需确认"},
}

func (m *Model) renderApprovalModal(boxW, innerW int) string {
	var lines []string
	lines = append(lines, m.theme.AccentBold.Render("工具审批策略 (/approval)"))
	lines = append(lines, m.theme.Dim.Render(strings.Repeat("─", innerW)))
	cur := m.runner.Approval
	for i, opt := range approvalOptions {
		cursor := "  "
		if i == m.modalIdx {
			cursor = m.theme.AccentBold.Render("› ")
		}
		mark := " "
		if opt.Policy == cur {
			mark = m.theme.Success.Render("●")
		}
		lines = append(lines, WrapText(fmt.Sprintf("%s%s %s", cursor, mark, opt.Desc), innerW))
	}
	lines = append(lines, m.theme.Dim.Render(strings.Repeat("─", innerW)))
	lines = append(lines, m.theme.Muted.Render("↑/↓ 选择 · Enter 确认 · Esc 关闭"))
	return m.theme.ModalBox.Width(boxW).Render(strings.Join(lines, "\n"))
}

type modeOption struct {
	Mode string
	Desc string
}

var modeOptions = []modeOption{
	{"default", "default (Agent) — 允许读写文件并执行命令"},
	{"plan", "plan (只读规划) — 仅允许 read_file / list_dir，先出方案"},
}

func (m *Model) renderModeModal(boxW, innerW int) string {
	var lines []string
	lines = append(lines, m.theme.AccentBold.Render("运行模式 (/mode)"))
	lines = append(lines, m.theme.Dim.Render(strings.Repeat("─", innerW)))
	for i, opt := range modeOptions {
		cursor := "  "
		if i == m.modalIdx {
			cursor = m.theme.AccentBold.Render("› ")
		}
		mark := " "
		if opt.Mode == m.session.Mode {
			mark = m.theme.Success.Render("●")
		}
		lines = append(lines, WrapText(fmt.Sprintf("%s%s %s", cursor, mark, opt.Desc), innerW))
	}
	lines = append(lines, m.theme.Dim.Render(strings.Repeat("─", innerW)))
	lines = append(lines, m.theme.Muted.Render("↑/↓ 选择 · Enter 确认 · Esc 关闭"))
	return m.theme.ModalBox.Width(boxW).Render(strings.Join(lines, "\n"))
}

func (m *Model) renderLoginModal(boxW, innerW int) string {
	var lines []string
	lines = append(lines, m.theme.AccentBold.Render("WorkBuddy 登录 (/login — 适配 SSH)"))
	lines = append(lines, m.theme.Dim.Render(strings.Repeat("─", innerW)))
	switch m.loginStage {
	case loginMenu:
		opts := []string{
			"1. 浏览器链接授权（打印登录链接，复制到本机浏览器完成授权）",
			"2. 输入 API Key（https://www.workbuddy.cn/profile/keys）",
		}
		for i, opt := range opts {
			cursor := "  "
			if i == m.modalIdx {
				cursor = m.theme.AccentBold.Render("› ")
			}
			lines = append(lines, WrapText(cursor+opt, innerW))
		}
		if m.loginErr != "" {
			lines = append(lines, "", m.theme.Error.Render(WrapText("错误: "+m.loginErr, innerW)))
		}
		lines = append(lines, m.theme.Dim.Render(strings.Repeat("─", innerW)))
		lines = append(lines, m.theme.Muted.Render("↑/↓ 选择 · Enter 继续 · Esc 关闭"))
	case loginBrowserPolling:
		if m.loginAuthURL == "" {
			lines = append(lines, m.spinner.View()+" 正在申请登录授权链接...")
		} else {
			lines = append(lines, m.theme.Success.Render("请在本机浏览器中打开以下链接完成登录："))
			lines = append(lines, "")
			lines = append(lines, m.theme.Accent.Render(WrapText(m.loginAuthURL, innerW)))
			lines = append(lines, "")
			lines = append(lines, m.spinner.View()+" "+m.theme.Muted.Render("等待浏览器授权完成（最多 5 分钟）..."))
		}
		if m.loginErr != "" {
			lines = append(lines, "", m.theme.Error.Render(WrapText("错误: "+m.loginErr, innerW)))
		}
		lines = append(lines, m.theme.Dim.Render(strings.Repeat("─", innerW)))
		lines = append(lines, m.theme.Muted.Render("Esc 取消登录"))
	case loginAPIKeyInput:
		lines = append(lines, "请输入 WorkBuddy API Key（输入内容已隐藏）：")
		masked := strings.Repeat("*", len([]rune(m.loginAPIKey)))
		if masked == "" {
			masked = m.theme.Dim.Render("(请粘贴或输入密钥...)")
		} else {
			masked = m.theme.UserText.Render(masked)
		}
		lines = append(lines, "› "+masked)
		if m.loginErr != "" {
			lines = append(lines, "", m.theme.Error.Render(WrapText("错误: "+m.loginErr, innerW)))
		}
		lines = append(lines, m.theme.Dim.Render(strings.Repeat("─", innerW)))
		lines = append(lines, m.theme.Muted.Render("Enter 保存 · Backspace 删除 · Esc 返回"))
	}
	return m.theme.ModalBox.Width(boxW).Render(strings.Join(lines, "\n"))
}

func (m *Model) renderHelpModal(boxW, innerW int) string {
	var lines []string
	lines = append(lines, m.theme.AccentBold.Render("WorkBuddy TUI 快捷键与斜杠命令"))
	lines = append(lines, m.theme.Dim.Render(strings.Repeat("─", innerW)))
	lines = append(lines,
		m.theme.Accent.Render("快捷键:"),
		"  Enter             发送消息 / 确认选择",
		"  !                进入命令模式（!command 直接执行一次，单 ! 切换）",
		"  Ctrl+J / Alt+Enter 换行（SSH 终端通用）",
		"  Tab               补全 / 命令或 @ 文件路径",
		"  ↑ / ↓             历史输入 / 菜单选择",
		"  PgUp / PgDn       滚动对话（Ctrl+U / Ctrl+D 半页）",
		"  Esc               停止当前生成 / 关闭弹窗",
		"  Ctrl+T            展开或折叠模型思考过程",
		"  Ctrl+O            切换工具输出详细/精简模式",
		"  Ctrl+M            开关鼠标滚轮捕获（关闭后可 SSH 划词复制）",
		"  Ctrl+C            清空输入 / 中断生成 / 连按两次退出",
		"",
		m.theme.Accent.Render("常用命令:"),
	)
	for _, cmd := range SlashCommands {
		lines = append(lines, WrapText(fmt.Sprintf("  %-11s %s", cmd.Name, cmd.Description), innerW))
	}
	lines = append(lines, m.theme.Dim.Render(strings.Repeat("─", innerW)))
	lines = append(lines, m.theme.Muted.Render("按 Esc 或 Enter 关闭"))
	return m.theme.ModalBox.Width(boxW).Render(strings.Join(lines, "\n"))
}
