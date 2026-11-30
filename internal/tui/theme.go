package tui

import (
	"os"
	"strings"

	// Blank import: its init() pins the assumed terminal background before
	// bubbletea's init() can block on the 5s OSC 11 probe. See the package
	// comment for the full story.
	_ "github.com/MobiusQAQ/wb-tui/internal/termfix"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

type Theme struct {
	Name       string
	Accent     lipgloss.Style
	AccentBold lipgloss.Style
	UserPrompt lipgloss.Style
	UserText   lipgloss.Style
	Success    lipgloss.Style
	Warning    lipgloss.Style
	Error      lipgloss.Style
	Muted      lipgloss.Style
	Dim        lipgloss.Style
	Thinking   lipgloss.Style
	CardBorder lipgloss.Style
	BoxBorder  lipgloss.Style
	FocusBox   lipgloss.Style
	ModalBox   lipgloss.Style
	PermBox    lipgloss.Style
	PopupBox   lipgloss.Style
	PopupSel   lipgloss.Style
	DiffAdd    lipgloss.Style
	DiffDel    lipgloss.Style
	CodeBlock  lipgloss.Style
	InlineCode lipgloss.Style
	Heading    lipgloss.Style
	StatusBar  lipgloss.Style
	Badge      lipgloss.Style
}

// InitColorProfile configures lipgloss/termenv color support from environment
// variables without sending blocking OSC 11 terminal queries over SSH/ConPTY.
func InitColorProfile() {
	if os.Getenv("NO_COLOR") != "" {
		lipgloss.SetColorProfile(termenv.Ascii)
		return
	}
	ct := strings.ToLower(os.Getenv("COLORTERM"))
	term := strings.ToLower(os.Getenv("TERM"))
	if ct == "truecolor" || ct == "24bit" || os.Getenv("WT_SESSION") != "" {
		lipgloss.SetColorProfile(termenv.TrueColor)
		return
	}
	if strings.Contains(term, "256color") {
		lipgloss.SetColorProfile(termenv.ANSI256)
		return
	}
	if term == "dumb" {
		lipgloss.SetColorProfile(termenv.Ascii)
		return
	}
	// Default to ANSI256 for SSH compatibility across Windows ConPTY, Termux, macOS, Linux.
	lipgloss.SetColorProfile(termenv.ANSI256)
}

func BuildTheme(mode string) Theme {
	isLight := strings.EqualFold(mode, "light")
	if isLight {
		return Theme{
			Name:       "light",
			Accent:     lipgloss.NewStyle().Foreground(lipgloss.Color("25")),
			AccentBold: lipgloss.NewStyle().Foreground(lipgloss.Color("25")).Bold(true),
			UserPrompt: lipgloss.NewStyle().Foreground(lipgloss.Color("25")).Bold(true),
			UserText:   lipgloss.NewStyle().Foreground(lipgloss.Color("234")).Bold(true),
			Success:    lipgloss.NewStyle().Foreground(lipgloss.Color("28")),
			Warning:    lipgloss.NewStyle().Foreground(lipgloss.Color("130")),
			Error:      lipgloss.NewStyle().Foreground(lipgloss.Color("160")),
			Muted:      lipgloss.NewStyle().Foreground(lipgloss.Color("243")),
			Dim:        lipgloss.NewStyle().Foreground(lipgloss.Color("246")),
			Thinking:   lipgloss.NewStyle().Foreground(lipgloss.Color("243")).Italic(true),
			CardBorder: lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("250")).Padding(0, 1),
			BoxBorder:  lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("248")).Padding(0, 1),
			FocusBox:   lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("25")).Padding(0, 1),
			ModalBox:   lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("25")).Padding(1, 2),
			PermBox:    lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("130")).Padding(0, 1),
			PopupBox:   lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("246")).Padding(0, 1),
			PopupSel:   lipgloss.NewStyle().Foreground(lipgloss.Color("231")).Background(lipgloss.Color("25")).Bold(true),
			DiffAdd:    lipgloss.NewStyle().Foreground(lipgloss.Color("28")),
			DiffDel:    lipgloss.NewStyle().Foreground(lipgloss.Color("160")),
			CodeBlock:  lipgloss.NewStyle().Foreground(lipgloss.Color("236")),
			InlineCode: lipgloss.NewStyle().Foreground(lipgloss.Color("25")).Bold(true),
			Heading:    lipgloss.NewStyle().Foreground(lipgloss.Color("25")).Bold(true),
			StatusBar:  lipgloss.NewStyle().Foreground(lipgloss.Color("242")),
			Badge:      lipgloss.NewStyle().Foreground(lipgloss.Color("231")).Background(lipgloss.Color("25")).Padding(0, 1),
		}
	}

	return Theme{
		Name:       "dark",
		Accent:     lipgloss.NewStyle().Foreground(lipgloss.Color("39")),
		AccentBold: lipgloss.NewStyle().Foreground(lipgloss.Color("39")).Bold(true),
		UserPrompt: lipgloss.NewStyle().Foreground(lipgloss.Color("39")).Bold(true),
		UserText:   lipgloss.NewStyle().Foreground(lipgloss.Color("255")).Bold(true),
		Success:    lipgloss.NewStyle().Foreground(lipgloss.Color("42")),
		Warning:    lipgloss.NewStyle().Foreground(lipgloss.Color("214")),
		Error:      lipgloss.NewStyle().Foreground(lipgloss.Color("203")),
		Muted:      lipgloss.NewStyle().Foreground(lipgloss.Color("245")),
		Dim:        lipgloss.NewStyle().Foreground(lipgloss.Color("241")),
		Thinking:   lipgloss.NewStyle().Foreground(lipgloss.Color("245")).Italic(true),
		CardBorder: lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("238")).Padding(0, 1),
		BoxBorder:  lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("240")).Padding(0, 1),
		FocusBox:   lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("39")).Padding(0, 1),
		ModalBox:   lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("39")).Padding(1, 2),
		PermBox:    lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("214")).Padding(0, 1),
		PopupBox:   lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("240")).Padding(0, 1),
		PopupSel:   lipgloss.NewStyle().Foreground(lipgloss.Color("232")).Background(lipgloss.Color("39")).Bold(true),
		DiffAdd:    lipgloss.NewStyle().Foreground(lipgloss.Color("42")),
		DiffDel:    lipgloss.NewStyle().Foreground(lipgloss.Color("203")),
		CodeBlock:  lipgloss.NewStyle().Foreground(lipgloss.Color("252")),
		InlineCode: lipgloss.NewStyle().Foreground(lipgloss.Color("81")),
		Heading:    lipgloss.NewStyle().Foreground(lipgloss.Color("81")).Bold(true),
		StatusBar:  lipgloss.NewStyle().Foreground(lipgloss.Color("245")),
		Badge:      lipgloss.NewStyle().Foreground(lipgloss.Color("232")).Background(lipgloss.Color("39")).Bold(true).Padding(0, 1),
	}
}
