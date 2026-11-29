package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

func (m *Model) updatePopups() {
	if m.shellMode {
		m.popupMode = ""
		m.popupIdx = 0
		return
	}
	val := m.composer.Value()
	if strings.HasPrefix(val, "/") && !strings.Contains(val, "\n") && !strings.Contains(val, " ") {
		matches := MatchSlashCommands(val)
		if len(matches) > 0 {
			m.popupMode = "slash"
			m.slashItems = matches
			if m.popupIdx >= len(matches) {
				m.popupIdx = 0
			}
			return
		}
	}
	if idx := strings.LastIndexByte(val, '@'); idx >= 0 {
		prevOK := idx == 0 || val[idx-1] == ' ' || val[idx-1] == '\n'
		query := val[idx+1:]
		if prevOK && !strings.ContainsAny(query, " \n\t") {
			matches := MatchWorkspaceFiles(m.files, query, 8)
			if len(matches) > 0 {
				m.popupMode = "file"
				m.fileItems = matches
				if m.popupIdx >= len(matches) {
					m.popupIdx = 0
				}
				return
			}
		}
	}
	m.popupMode = ""
	m.popupIdx = 0
}

func (m *Model) applyPopupSelection(submit bool) tea.Cmd {
	if m.popupMode == "slash" && m.popupIdx >= 0 && m.popupIdx < len(m.slashItems) {
		cmdName := m.slashItems[m.popupIdx].Name
		m.popupMode = ""
		if submit {
			m.composer.Reset()
			m.resizeComponents()
			return m.runSlashCommand(cmdName)
		}
		m.composer.SetValue(cmdName + " ")
		m.composer.CursorEnd()
		m.resizeComponents()
		return nil
	}
	if m.popupMode == "file" && m.popupIdx >= 0 && m.popupIdx < len(m.fileItems) {
		file := m.fileItems[m.popupIdx]
		val := m.composer.Value()
		if idx := strings.LastIndexByte(val, '@'); idx >= 0 {
			m.composer.SetValue(val[:idx] + "@" + file + " ")
			m.composer.CursorEnd()
		}
		m.popupMode = ""
		m.resizeComponents()
		return nil
	}
	return nil
}

func (m *Model) renderPopup() string {
	w := m.width - 6
	if w < 30 {
		w = 30
	}
	var lines []string
	if m.popupMode == "slash" {
		limit := 6
		if len(m.slashItems) < limit {
			limit = len(m.slashItems)
		}
		for i := 0; i < limit; i++ {
			c := m.slashItems[i]
			row := fmt.Sprintf("%-12s %s", c.Name, c.Description)
			row = WrapText(row, w)
			if i == m.popupIdx {
				lines = append(lines, m.theme.PopupSel.Render(" "+row+" "))
			} else {
				lines = append(lines, " "+m.theme.Muted.Render(row))
			}
		}
	} else if m.popupMode == "file" {
		limit := 6
		if len(m.fileItems) < limit {
			limit = len(m.fileItems)
		}
		for i := 0; i < limit; i++ {
			f := WrapText(m.fileItems[i], w)
			if i == m.popupIdx {
				lines = append(lines, m.theme.PopupSel.Render(" "+f+" "))
			} else {
				lines = append(lines, " "+m.theme.Muted.Render(f))
			}
		}
	}
	return m.theme.PopupBox.Width(m.width - 2).Render(strings.Join(lines, "\n"))
}
