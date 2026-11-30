// Package termfix neutralizes the blocking OSC 11 terminal-capability probe that
// Bubble Tea triggers at process start.
//
// # Why this exists
//
// bubbletea v1 has a package `init()` that calls lipgloss.HasDarkBackground()
// (see bubbletea@v1.3.10/tea_init.go). lipgloss then asks termenv for the
// terminal background, and termenv writes "ESC ] 11 ; ? ST" followed by a
// cursor-position report ("ESC [ 6n") and then blocks reading the reply for up
// to termenv.OSCTimeout — 5 seconds.
//
// Terminals that do not implement OSC 11 never answer: Windows ConPTY, mosh,
// several Android/SSH clients, tmux/screen in some configurations, and any pty
// without an emulator attached (CI runners, `script`, expect). Those users get a
// blank screen for five seconds before the first frame, which is exactly the
// class of hang this project already tried to avoid in InitColorProfile.
//
// Setting an explicit background makes lipgloss short-circuit the query: with
// `explicitBackgroundColor` set, Renderer.HasDarkBackground() returns the cached
// value and never calls into termenv.
//
// # Ordering
//
// This init must run before bubbletea's init. Go initializes imported packages
// in sorted import-path order, and this module's path
// ("github.com/MobiusQAQ/wb-tui/...") sorts before "github.com/charmbracelet/...",
// so any package that imports both gets termfix first. Keep the module path's
// leading "M" if you fork, or re-verify startup latency after renaming.
package termfix

import (
	"os"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// BackgroundEnv lets operators override the assumed terminal background:
//
//	WB_TERM_BACKGROUND=light|dark
//
// The value only affects lipgloss adaptive colors (this TUI picks its palette
// from --theme), so the default "dark" is safe; the point is to avoid the query.
const BackgroundEnv = "WB_TERM_BACKGROUND"

// DisableEnv restores upstream behaviour (query the terminal, block up to 5s on
// terminals that do not answer). Useful when debugging colour detection.
const DisableEnv = "WB_OSC_QUERY"

func init() {
	if os.Getenv(DisableEnv) != "" {
		return
	}
	lipgloss.SetHasDarkBackground(AssumeDark())
}

// AssumeDark reports whether this process assumes a dark terminal background.
// It never talks to the terminal: WB_TERM_BACKGROUND wins, then COLORFGBG
// (exported by rxvt/xterm-compatible terminals, "fg;bg"), then dark.
func AssumeDark() bool {
	if v := strings.ToLower(strings.TrimSpace(os.Getenv(BackgroundEnv))); v != "" {
		switch v {
		case "light", "bright", "white":
			return false
		case "dark", "black":
			return true
		}
	}
	if fgbg := os.Getenv("COLORFGBG"); fgbg != "" {
		parts := strings.Split(fgbg, ";")
		if n, err := strconv.Atoi(strings.TrimSpace(parts[len(parts)-1])); err == nil {
			// 0-6 and 8 are dark; 7 (light grey), 9-15 are bright.
			return n < 7 || n == 8
		}
	}
	return true
}
