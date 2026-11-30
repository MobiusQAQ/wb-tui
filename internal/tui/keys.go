package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/MobiusQAQ/wb-tui/internal/agent"
	"github.com/MobiusQAQ/wb-tui/internal/wb"
	tea "github.com/charmbracelet/bubbletea"
)

func (m *Model) handleKey(msg tea.KeyMsg) tea.Cmd {
	key := msg.String()

	if key == "ctrl+c" {
		if m.modal != modalNone {
			m.closeModal()
			return nil
		}
		if m.busy {
			m.cancelTurn()
			return nil
		}
		if strings.TrimSpace(m.composer.Value()) != "" {
			m.composer.Reset()
			m.updatePopups()
			m.resizeComponents()
			return nil
		}
		if time.Since(m.ctrlCPendingAt) < 1500*time.Millisecond {
			return tea.Quit
		}
		m.ctrlCPendingAt = time.Now()
		m.statusToast = "再按一次 Ctrl+C 退出"
		return nil
	}
	m.statusToast = ""

	// Modals are handled first: when a permission request arrived while a panel
	// was open, Enter used to grant "允许本次" invisibly (the panel was the only
	// thing rendered), so the user approved write_file/bash by accident.
	if m.modal != modalNone {
		return m.handleModalKey(msg)
	}

	if m.pendingPerm != nil {
		switch key {
		case "y", "Y", "enter":
			m.resolvePermission(agent.PermAllowOnce)
			return nil
		case "a", "A":
			m.resolvePermission(agent.PermAllowSession)
			return nil
		case "n", "N", "esc":
			m.resolvePermission(agent.PermDeny)
			return nil
		}
		return nil
	}

	switch key {
	case "esc":
		if m.shellMode {
			m.shellMode = false
			m.popupMode = ""
			m.composer.Placeholder = "输入消息，/ 查看命令，@ 引用工作区文件 (Enter 发送 · Ctrl+J 换行)..."
			m.resizeComponents()
			m.addNotice("已退出命令模式", false)
			return nil
		}
		if m.popupMode != "" {
			m.popupMode = ""
			m.resizeComponents()
			return nil
		}
		if m.busy {
			m.cancelTurn()
			return nil
		}
	case "ctrl+t":
		m.showThinking = !m.showThinking
		m.saveConfig()
		m.refreshViewport()
		return nil
	case "ctrl+o":
		m.verboseTools = !m.verboseTools
		m.saveConfig()
		m.refreshViewport()
		return nil
	case "ctrl+m":
		m.mouseEnabled = !m.mouseEnabled
		m.viewport.MouseWheelEnabled = m.mouseEnabled
		m.saveConfig()
		if m.mouseEnabled {
			m.statusToast = "已启用鼠标滚轮"
			return tea.EnableMouseCellMotion
		}
		m.statusToast = "已关闭鼠标捕获（可直接划词复制）"
		return tea.DisableMouse
	case "ctrl+l":
		m.refreshViewport()
		return nil
	case "pgup", "ctrl+u":
		m.viewport.HalfViewUp()
		m.autoFollow = m.viewport.AtBottom()
		return nil
	case "pgdown", "ctrl+d":
		m.viewport.HalfViewDown()
		m.autoFollow = m.viewport.AtBottom()
		return nil
	}

	if m.popupMode != "" {
		switch key {
		case "up":
			if m.popupIdx > 0 {
				m.popupIdx--
			}
			return nil
		case "down":
			maxIdx := len(m.slashItems) - 1
			if m.popupMode == "file" {
				maxIdx = len(m.fileItems) - 1
			}
			if m.popupIdx < maxIdx {
				m.popupIdx++
			}
			return nil
		case "tab":
			m.applyPopupSelection(false)
			return nil
		case "enter":
			return m.applyPopupSelection(true)
		}
	}

	if key == "up" && m.composer.Line() == 0 && len(m.history) > 0 {
		if m.historyIdx == -1 {
			m.draftInput = m.composer.Value()
			m.historyIdx = len(m.history) - 1
		} else if m.historyIdx > 0 {
			m.historyIdx--
		}
		m.composer.SetValue(m.history[m.historyIdx])
		m.composer.CursorEnd()
		m.updatePopups()
		m.resizeComponents()
		return nil
	}
	if key == "down" && m.historyIdx >= 0 && m.composer.Line() == m.composer.LineCount()-1 {
		if m.historyIdx < len(m.history)-1 {
			m.historyIdx++
			m.composer.SetValue(m.history[m.historyIdx])
		} else {
			m.historyIdx = -1
			m.composer.SetValue(m.draftInput)
		}
		m.composer.CursorEnd()
		m.updatePopups()
		m.resizeComponents()
		return nil
	}

	if key == "enter" {
		return m.submitComposer()
	}

	var cmd tea.Cmd
	m.composer, cmd = m.composer.Update(msg)
	m.updatePopups()
	m.resizeComponents()
	return cmd
}

func (m *Model) resolvePermission(dec agent.PermissionDecision) {
	if m.pendingPerm == nil {
		return
	}
	req := m.pendingPerm
	m.pendingPerm = nil
	req.Reply <- dec
	m.resizeComponents()
}

func (m *Model) cancelTurn() {
	if m.turnCancel != nil {
		m.turnCancel()
	}
}

func (m *Model) closeModal() {
	if m.loginCancel != nil {
		m.loginCancel()
		m.loginCancel = nil
	}
	m.modal = modalNone
	m.modalFilter = ""
	m.modalIdx = 0
	m.loginErr = ""
}

func (m *Model) handleModalKey(msg tea.KeyMsg) tea.Cmd {
	key := msg.String()
	if key == "esc" {
		if m.modal == modalLogin && m.loginStage == loginAPIKeyInput {
			m.loginStage = loginMenu
			m.loginAPIKey = ""
			m.loginErr = ""
			return nil
		}
		m.closeModal()
		return nil
	}

	switch m.modal {
	case modalHelp:
		if key == "enter" || key == "q" {
			m.closeModal()
		}
		return nil

	case modalModel:
		items := m.filteredModels()
		switch key {
		case "up":
			if m.modalIdx > 0 {
				m.modalIdx--
			}
		case "down":
			if m.modalIdx < len(items)-1 {
				m.modalIdx++
			}
		case "ctrl+r":
			return fetchModelsCmd()
		case "enter":
			if m.modalIdx >= 0 && m.modalIdx < len(items) {
				chosen := items[m.modalIdx]
				m.switchModel(chosen.ID)
				m.closeModal()
			}
		case "backspace":
			r := []rune(m.modalFilter)
			if len(r) > 0 {
				m.modalFilter = string(r[:len(r)-1])
				m.modalIdx = 0
			}
		default:
			if msg.Type == tea.KeyRunes {
				m.modalFilter += string(msg.Runes)
				m.modalIdx = 0
			}
		}
		return nil

	case modalEffort:
		choices := wb.EffortChoices(m.session.Model)
		switch key {
		case "up":
			if m.modalIdx > 0 {
				m.modalIdx--
			}
		case "down":
			if m.modalIdx < len(choices)-1 {
				m.modalIdx++
			}
		case "enter":
			if m.modalIdx >= 0 && m.modalIdx < len(choices) {
				m.session.Effort = choices[m.modalIdx].Value
				m.saveConfig()
				m.addNotice("思考深度已设为: "+choices[m.modalIdx].Value, false)
				m.closeModal()
			}
		}
		return nil

	case modalSessions:
		switch key {
		case "up":
			if m.modalIdx > 0 {
				m.modalIdx--
			}
		case "down":
			if m.modalIdx < len(m.sessionsList)-1 {
				m.modalIdx++
			}
		case "enter":
			if m.modalIdx >= 0 && m.modalIdx < len(m.sessionsList) {
				chosen := m.sessionsList[m.modalIdx]
				m.session = chosen
				if len(m.roots) > 0 {
					m.session.Cwd = m.roots[0]
					m.session.Roots = m.roots
				}
				m.replaySession(chosen)
				m.addNotice(fmt.Sprintf("已恢复会话 %s (%d 条消息)", chosen.ID, len(chosen.Messages)), false)
				m.closeModal()
				m.autoFollow = true
				m.refreshViewport()
			}
		}
		return nil

	case modalApproval:
		switch key {
		case "up":
			if m.modalIdx > 0 {
				m.modalIdx--
			}
		case "down":
			if m.modalIdx < len(approvalOptions)-1 {
				m.modalIdx++
			}
		case "enter":
			if m.modalIdx >= 0 && m.modalIdx < len(approvalOptions) {
				p := approvalOptions[m.modalIdx].Policy
				m.runner.SetPolicy(p)
				m.saveConfig()
				m.addNotice("工具审批策略已设为: "+string(p), false)
				m.closeModal()
			}
		}
		return nil

	case modalMode:
		switch key {
		case "up":
			if m.modalIdx > 0 {
				m.modalIdx--
			}
		case "down":
			if m.modalIdx < len(modeOptions)-1 {
				m.modalIdx++
			}
		case "enter":
			if m.modalIdx >= 0 && m.modalIdx < len(modeOptions) {
				m.session.Mode = modeOptions[m.modalIdx].Mode
				m.saveConfig()
				m.addNotice("运行模式已设为: "+m.session.Mode, false)
				m.closeModal()
			}
		}
		return nil

	case modalLogin:
		switch m.loginStage {
		case loginMenu:
			switch key {
			case "up":
				if m.modalIdx > 0 {
					m.modalIdx--
				}
			case "down":
				if m.modalIdx < 1 {
					m.modalIdx++
				}
			case "enter":
				m.loginErr = ""
				if m.modalIdx == 0 {
					m.loginStage = loginBrowserPolling
					m.loginAuthURL = ""
					return startBrowserLoginCmd()
				}
				m.loginStage = loginAPIKeyInput
				m.loginAPIKey = ""
			}
		case loginAPIKeyInput:
			switch key {
			case "enter":
				sess, err := wb.LoginWithAPIKey(m.loginAPIKey)
				if err != nil {
					m.loginErr = err.Error()
					return nil
				}
				m.loginAPIKey = ""
				m.closeModal()
				m.addNotice("✓ API Key 登录成功: "+sess.Account.UID, false)
				return fetchModelsCmd()
			case "backspace":
				r := []rune(m.loginAPIKey)
				if len(r) > 0 {
					m.loginAPIKey = string(r[:len(r)-1])
				}
			default:
				if msg.Type == tea.KeyRunes {
					m.loginAPIKey += string(msg.Runes)
				}
			}
		}
	}
	return nil
}
