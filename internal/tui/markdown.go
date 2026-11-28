package tui

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

var (
	inlineCodeRe = regexp.MustCompile("`([^`]+)`")
	boldRe       = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	orderedRe    = regexp.MustCompile(`^(\s*)(\d+)\.\s+(.*)$`)
	headingRe    = regexp.MustCompile(`^(#{1,6})\s+(.*)$`)
	hrRe         = regexp.MustCompile(`^\s*(?:---+|\*\*\*+|___+)\s*$`)
)

// WrapText wraps plain text to maxWidth display columns cleanly handling CJK wide runes.
func WrapText(text string, maxWidth int) string {
	if maxWidth <= 4 {
		return text
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	rawLines := strings.Split(text, "\n")
	out := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		wrapped := wrapSingleLine(line, maxWidth)
		out = append(out, wrapped...)
	}
	return strings.Join(out, "\n")
}

func wrapSingleLine(line string, maxWidth int) []string {
	if line == "" {
		return []string{""}
	}
	if runewidth.StringWidth(line) <= maxWidth {
		return []string{line}
	}
	var out []string
	var cur strings.Builder
	curW := 0
	runes := []rune(line)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		rw := runewidth.RuneWidth(r)
		if curW+rw > maxWidth && curW > 0 {
			s := cur.String()
			// Prefer breaking at last ASCII space if close to end.
			if !isWide(r) && !unicode.IsSpace(r) {
				if lastSpace := strings.LastIndexByte(s, ' '); lastSpace > len(s)/2 {
					out = append(out, strings.TrimRight(s[:lastSpace], " "))
					rem := strings.TrimLeft(s[lastSpace+1:], " ")
					cur.Reset()
					cur.WriteString(rem)
					curW = runewidth.StringWidth(rem)
				} else {
					out = append(out, s)
					cur.Reset()
					curW = 0
				}
			} else {
				out = append(out, strings.TrimRight(s, " "))
				cur.Reset()
				curW = 0
				if unicode.IsSpace(r) {
					continue
				}
			}
		}
		cur.WriteRune(r)
		curW += rw
	}
	if cur.Len() > 0 || len(out) == 0 {
		out = append(out, cur.String())
	}
	return out
}

func isWide(r rune) bool {
	return runewidth.RuneWidth(r) > 1
}

// RenderMarkdown renders markdown text cleanly for terminal/SSH display with CJK-aware wrapping.
func RenderMarkdown(src string, width int, th Theme) string {
	if width < 16 {
		width = 16
	}
	src = strings.ReplaceAll(src, "\r\n", "\n")
	lines := strings.Split(src, "\n")
	var out []string

	inCode := false
	codeLang := ""
	var codeBuf []string

	flushCode := func() {
		headerLabel := "code"
		if codeLang != "" {
			headerLabel = codeLang
		}
		barW := width - 4
		if barW < 10 {
			barW = 10
		}
		ruleLen := barW - runewidth.StringWidth(headerLabel) - 4
		if ruleLen < 2 {
			ruleLen = 2
		}
		top := th.Dim.Render("  ╭─ " + headerLabel + " " + strings.Repeat("─", ruleLen))
		out = append(out, top)
		for _, cl := range codeBuf {
			for _, wl := range wrapSingleLine(cl, width-5) {
				out = append(out, th.Dim.Render("  │ ")+th.CodeBlock.Render(wl))
			}
		}
		out = append(out, th.Dim.Render("  ╰"+strings.Repeat("─", barW-1)))
		codeBuf = nil
		codeLang = ""
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			if !inCode {
				inCode = true
				codeLang = strings.TrimSpace(strings.TrimPrefix(trimmed, "```"))
				codeBuf = nil
			} else {
				inCode = false
				flushCode()
			}
			continue
		}
		if inCode {
			codeBuf = append(codeBuf, line)
			continue
		}

		if hrRe.MatchString(line) {
			w := width - 2
			if w < 8 {
				w = 8
			}
			out = append(out, th.Dim.Render(strings.Repeat("─", w)))
			continue
		}

		if m := headingRe.FindStringSubmatch(line); m != nil {
			level := len(m[1])
			title := renderInline(m[2], th)
			prefix := ""
			if level == 1 {
				prefix = "▌ "
			} else if level == 2 {
				prefix = "▍ "
			}
			for _, wl := range wrapSingleLine(m[2], width-4) {
				_ = title
				out = append(out, th.Heading.Render(prefix+wl))
				prefix = strings.Repeat(" ", runewidth.StringWidth(prefix))
			}
			continue
		}

		if strings.HasPrefix(trimmed, ">") {
			body := strings.TrimSpace(strings.TrimPrefix(trimmed, ">"))
			for _, wl := range wrapSingleLine(body, width-4) {
				out = append(out, th.Dim.Render("│ ")+th.Muted.Render(renderInline(wl, th)))
			}
			continue
		}

		if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") {
			indent := len(line) - len(strings.TrimLeft(line, " "))
			if indent > 8 {
				indent = 8
			}
			pad := strings.Repeat(" ", indent)
			body := trimmed[2:]
			wrapped := wrapSingleLine(body, width-indent-4)
			for idx, wl := range wrapped {
				if idx == 0 {
					out = append(out, pad+th.Accent.Render("• ")+renderInline(wl, th))
				} else {
					out = append(out, pad+"  "+renderInline(wl, th))
				}
			}
			continue
		}

		if m := orderedRe.FindStringSubmatch(line); m != nil {
			indent := len(m[1])
			if indent > 8 {
				indent = 8
			}
			pad := strings.Repeat(" ", indent)
			numPrefix := m[2] + ". "
			pw := runewidth.StringWidth(numPrefix)
			wrapped := wrapSingleLine(m[3], width-indent-pw-2)
			for idx, wl := range wrapped {
				if idx == 0 {
					out = append(out, pad+th.Accent.Render(numPrefix)+renderInline(wl, th))
				} else {
					out = append(out, pad+strings.Repeat(" ", pw)+renderInline(wl, th))
				}
			}
			continue
		}

		if trimmed == "" {
			out = append(out, "")
			continue
		}

		for _, wl := range wrapSingleLine(line, width-2) {
			out = append(out, renderInline(wl, th))
		}
	}

	if inCode && len(codeBuf) > 0 {
		flushCode()
	}
	return strings.Join(out, "\n")
}

func renderInline(line string, th Theme) string {
	// Style `inline code` and **bold** safely without breaking ANSI spans.
	boldStyle := lipgloss.NewStyle().Bold(true)
	res := inlineCodeRe.ReplaceAllStringFunc(line, func(m string) string {
		inner := strings.TrimSuffix(strings.TrimPrefix(m, "`"), "`")
		return th.InlineCode.Render("`" + inner + "`")
	})
	res = boldRe.ReplaceAllStringFunc(res, func(m string) string {
		inner := strings.TrimSuffix(strings.TrimPrefix(m, "**"), "**")
		return boldStyle.Render(inner)
	})
	return res
}
