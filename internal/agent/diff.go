package agent

import (
	"fmt"
	"strings"
)

type DiffSummary struct {
	IsNewFile bool
	Added     int
	Removed   int
	Lines     []string
}

// BuildDiffSummary computes a compact, readable unified-like preview between old and new text.
func BuildDiffSummary(oldText, newText string, exists bool, maxLines int) DiffSummary {
	if maxLines <= 0 {
		maxLines = 24
	}
	newLines := splitLines(newText)
	if !exists {
		var preview []string
		for i, l := range newLines {
			if i >= maxLines {
				preview = append(preview, fmt.Sprintf("... (%d more lines)", len(newLines)-i))
				break
			}
			preview = append(preview, "+ "+l)
		}
		return DiffSummary{
			IsNewFile: true,
			Added:     len(newLines),
			Lines:     preview,
		}
	}
	oldLines := splitLines(oldText)

	// Simple Myers-lite LCS diff for small/medium files; fallback to summary on huge files.
	if len(oldLines)*len(newLines) > 400000 {
		return DiffSummary{
			Added:   len(newLines),
			Removed: len(oldLines),
			Lines:   []string{fmt.Sprintf("~ modified file (%d lines -> %d lines)", len(oldLines), len(newLines))},
		}
	}

	m, n := len(oldLines), len(newLines)
	dp := make([][]int, m+1)
	for i := range dp {
		dp[i] = make([]int, n+1)
	}
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			if oldLines[i] == newLines[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}

	type op struct {
		kind byte
		line string
	}
	var ops []op
	i, j := 0, 0
	added, removed := 0, 0
	for i < m && j < n {
		if oldLines[i] == newLines[j] {
			ops = append(ops, op{' ', oldLines[i]})
			i++
			j++
		} else if dp[i+1][j] >= dp[i][j+1] {
			ops = append(ops, op{'-', oldLines[i]})
			removed++
			i++
		} else {
			ops = append(ops, op{'+', newLines[j]})
			added++
			j++
		}
	}
	for i < m {
		ops = append(ops, op{'-', oldLines[i]})
		removed++
		i++
	}
	for j < n {
		ops = append(ops, op{'+', newLines[j]})
		added++
		j++
	}

	// Keep only changed hunks with 1 context line.
	keep := make([]bool, len(ops))
	for idx, o := range ops {
		if o.kind != ' ' {
			keep[idx] = true
			if idx > 0 {
				keep[idx-1] = true
			}
			if idx+1 < len(ops) {
				keep[idx+1] = true
			}
		}
	}

	var preview []string
	skipped := false
	for idx, o := range ops {
		if !keep[idx] {
			skipped = true
			continue
		}
		if skipped && len(preview) > 0 {
			preview = append(preview, "  ...")
		}
		skipped = false
		prefix := "  "
		if o.kind == '+' {
			prefix = "+ "
		} else if o.kind == '-' {
			prefix = "- "
		}
		preview = append(preview, prefix+o.line)
		if len(preview) >= maxLines {
			preview = append(preview, "... (diff truncated)")
			break
		}
	}
	if len(preview) == 0 {
		preview = []string{"  (no content changes)"}
	}
	return DiffSummary{
		Added:   added,
		Removed: removed,
		Lines:   preview,
	}
}

func splitLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	if s == "" {
		return nil
	}
	lines := strings.Split(s, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}
