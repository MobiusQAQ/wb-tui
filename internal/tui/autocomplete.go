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
		start, end := popupWindow(len(m.slashItems), m.popupIdx)
		for i := start; i < end; i++ {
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
		start, end := popupWindow(len(m.fileItems), m.popupIdx)
		for i := start; i < end; i++ {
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

// popupVisibleRows is how many suggestions fit in the popup.
const popupVisibleRows = 6

// popupWindow returns the slice of the suggestion list to render so the selected
// row is always on screen. Without it the list was drawn from index 0 while
// ↓/Enter could move far past it: pressing Enter then ran a command the user
// could not see (including /quit).
func popupWindow(total, selected int) (start, end int) {
	if total <= popupVisibleRows {
		return 0, total
	}
	if selected < 0 {
		selected = 0
	}
	if selected >= total {
		selected = total - 1
	}
	start = selected - popupVisibleRows + 1
	if start < 0 {
		start = 0
	}
	if start > total-popupVisibleRows {
		start = total - popupVisibleRows
	}
	return start, start + popupVisibleRows
}
