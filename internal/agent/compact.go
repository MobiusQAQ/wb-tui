package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/MobiusQAQ/wb-tui/internal/wb"
)

type CompactResult struct {
	OldTokens int
	NewTokens int
	OldCount  int
	NewCount  int
	Summary   string
}

// CompactContext condenses older messages into a structured summary while preserving
// workspace system prompts and recent conversation tail.
func CompactContext(ctx context.Context, session *wb.Session, customSystem string, roots []string) (*CompactResult, error) {
	if session == nil {
		return nil, errors.New("会话不存在")
	}
	if len(session.Messages) < 4 {
		return nil, errors.New("会话内容较少（少于 4 条消息），无需压缩")
	}

	EnsureWorkspaceSystemPrompt(session, roots, customSystem)

	// Identify system prompt header (index 0 and consecutive system messages)
	headerEnd := 0
	for headerEnd < len(session.Messages) && session.Messages[headerEnd].Role == "system" {
		headerEnd++
	}
	if headerEnd == 0 {
		headerEnd = 1
	}

	// Keep tail: at least the last 2 messages (e.g. user/assistant pair)
	tailCount := 2
	if len(session.Messages)-headerEnd > 6 {
		tailCount = 4
	}
	if headerEnd+tailCount >= len(session.Messages) {
		return nil, errors.New("可压缩的历史对话过少")
	}

	middleStart := headerEnd
	middleEnd := len(session.Messages) - tailCount

	// Never split a tool-call group: moving the boundary forward used to leave the
	// tail starting with tool results whose assistant(tool_calls) had been
	// summarised away, and clamping to len-1 produced exactly that orphan. Pull
	// the boundary back over the whole group instead; if nothing is left to
	// summarise, refuse rather than writing a malformed message list.
	for middleEnd > middleStart && session.Messages[middleEnd].Role == "tool" {
		middleEnd--
	}
	if middleStart >= middleEnd {
		return nil, errors.New("无足够历史内容可压缩")
	}

	middleMsgs := session.Messages[middleStart:middleEnd]

	// A previous compaction summary sits in this range once a session has been
	// compacted before. Summarising it again is how sessions decayed into
	// "summary of the summarisation request": the model must carry that text
	// forward verbatim and only fold in the new material.
	prevSummary, newMsgs := splitPrevSummary(middleMsgs)
	if len(newMsgs) == 0 || !hasSubstantive(newMsgs) {
		return nil, errors.New("可压缩的新内容不足，跳过本次压缩")
	}
	// Summarising a barely-started session produces "nothing has been read yet",
	// which makes the model restart its exploration after every compaction.
	if MinCompactMiddleTokens > 0 && wb.EstimateMessagesTokens(newMsgs) < MinCompactMiddleTokens {
		return nil, errors.New("历史内容过少，压缩收益为负，跳过")
	}
	middleMsgs = newMsgs
	tailMsgs := session.Messages[middleEnd:]

	oldTokens := wb.EstimateMessagesTokens(session.Messages)
	oldCount := len(session.Messages)

	// Generate summary (calls model if online, fallback if error or mock)
	summaryText, err := generateSummary(ctx, session.Model, prevSummary, middleMsgs)
	if err != nil || strings.TrimSpace(summaryText) == "" {
		summaryText = fallbackSummary(middleMsgs)
	}
	if prev := strings.TrimSpace(prevSummary); prev != "" {
		summaryText = mergeSummaries(prev, summaryText)
	}

	compactedUser := wb.Message{
		Role:    "user",
		Content: "[系统上下文压缩提示：以下为之前对话的结构化摘要]\n\n" + summaryText,
	}
	compactedAssistant := wb.Message{
		Role:    "assistant",
		Content: "已完整理解上述历史上下文摘要，我将基于此背景继续协助工作。",
	}

	if headerEnd+2+len(tailMsgs) >= len(session.Messages) {
		return nil, errors.New("压缩后消息数没有减少，跳过压缩")
	}

	var newMessages []wb.Message
	newMessages = append(newMessages, session.Messages[:headerEnd]...)
	newMessages = append(newMessages, compactedUser, compactedAssistant)
	newMessages = append(newMessages, tailMsgs...)

	session.Messages = newMessages
	session.UpdatedAt = time.Now().UnixMilli()
	newTokens := wb.EstimateMessagesTokens(session.Messages)
	if session.Stats != nil {
		session.Stats.LastContextTokens = newTokens
	}

	if err := wb.SaveSession(session); err != nil {
		return nil, fmt.Errorf("保存压缩后的会话失败: %w", err)
	}

	return &CompactResult{
		OldTokens: oldTokens,
		NewTokens: newTokens,
		OldCount:  oldCount,
		NewCount:  len(newMessages),
		Summary:   summaryText,
	}, nil
}

// hasSubstantive reports whether there is anything worth summarising: a user turn
// or a tool result. A middle that holds only the assistant's "已完整理解摘要"
// acknowledgement is what produced summaries that described summarising.
func hasSubstantive(msgs []wb.Message) bool {
	for _, m := range msgs {
		if m.Role == "tool" || (m.Role == "user" && strings.TrimSpace(wb.MessageText(m)) != "") {
			return true
		}
	}
	return false
}

// splitPrevSummary pulls the carried-forward compaction summary out of the
// middle slice and returns it with the remaining messages.
func splitPrevSummary(msgs []wb.Message) (string, []wb.Message) {
	var prev string
	kept := make([]wb.Message, 0, len(msgs))
	for _, m := range msgs {
		txt := wb.MessageText(m)
		if strings.HasPrefix(txt, compactionSummaryPrefix) || strings.Contains(txt, compactionSummaryPrefix) {
			prev = strings.TrimSpace(strings.ReplaceAll(txt, compactionSummaryPrefix, ""))
			continue
		}
		kept = append(kept, m)
	}
	return prev, kept
}

// MinCompactMiddleTokens is the least middle content worth summarising: below it
// the summary says "nothing read yet" and the model restarts its exploration.
var MinCompactMiddleTokens = 6000

const compactionSummaryPrefix = "[系统上下文压缩提示：以下为之前对话的结构化摘要]"

// mergeSummaries keeps the older summary's content and appends the new one, so a
// second pass never erases what the first one recorded.
func mergeSummaries(prev, next string) string {
	if strings.TrimSpace(next) == "" {
		return prev
	}
	return "## 此前摘要（不得丢弃）\n\n" + prev + "\n\n## 本轮新增摘要\n\n" + next
}

func generateSummary(ctx context.Context, model, prevSummary string, msgs []wb.Message) (string, error) {
	summaryPrompt := `你是一个代码和工程会话上下文提炼助手。请根据提供的历史对话内容，生成一份紧凑、精确、信息密度高的 Markdown 上下文摘要。
摘要必须包含以下章节：
1. 【核心目标与背景】：用户想解决的核心问题与项目背景。
2. 【关键结论与决策】：已确认的技术选型、架构决策或排查结论。
3. 【涉及的文件与改动】：已读取、修改、创建或删除的关键文件。
4. 【进度清单】：必须逐条列出已完成的操作（例如"已读取 f01.txt 到 f03.txt"）与待处理项，保留文件名、序号等可核对的标识，避免后续重复执行。
5. 【当前状态与遗留问题】：目前已完成什么，还剩下哪些未完成事项。
请直接输出 Markdown 内容，切勿输出寒暄或废话。`

	var promptMsgs []wb.Message
	promptMsgs = append(promptMsgs, wb.Message{
		Role:    "system",
		Content: summaryPrompt,
	})
	if prev := strings.TrimSpace(prevSummary); prev != "" {
		promptMsgs = append(promptMsgs, wb.Message{
			Role:    "user",
			Content: "【已有摘要，必须完整保留其中的已完成项、文件清单与结论，只允许在其基础上增补】\n\n" + prev,
		})
	}
	promptMsgs = append(promptMsgs, msgs...)
	promptMsgs = append(promptMsgs, wb.Message{
		Role:    "user",
		Content: "请为以上对话生成结构化上下文摘要。",
	})

	opts := wb.ChatOptions{
		Model:     model,
		Messages:  promptMsgs,
		TimeoutMs: 45000,
	}
	res, err := wb.CompleteChat(ctx, opts)
	if err != nil {
		return "", err
	}
	return res.Text, nil
}

func fallbackSummary(msgs []wb.Message) string {
	var userGoals []string
	var toolsUsed []string
	seenTools := map[string]bool{}

	for _, m := range msgs {
		txt := strings.TrimSpace(wb.MessageText(m))
		if m.Role == "user" && txt != "" {
			lines := strings.Split(txt, "\n")
			first := strings.TrimSpace(lines[0])
			// Count runes, not bytes: a 27-character Chinese line is 81 bytes but
			// only 27 runes, and slicing [:80] runes then panicked (crashing the
			// whole TUI from a goroutine).
			if r := []rune(first); len(r) > 80 {
				first = string(r[:80]) + "..."
			}
			userGoals = append(userGoals, "- "+first)
		}
		for _, tc := range m.ToolCalls {
			if !seenTools[tc.Function.Name] {
				seenTools[tc.Function.Name] = true
				toolsUsed = append(toolsUsed, tc.Function.Name)
			}
		}
	}

	var sb strings.Builder
	sb.WriteString("### 历史会话本地备用摘要\n\n")
	sb.WriteString("#### 用户主要输入/目标：\n")
	if len(userGoals) > 0 {
		if len(userGoals) > 5 {
			userGoals = userGoals[len(userGoals)-5:]
		}
		sb.WriteString(strings.Join(userGoals, "\n") + "\n\n")
	} else {
		sb.WriteString("- 交互历史包含早期讨论与操作\n\n")
	}

	if len(toolsUsed) > 0 {
		sb.WriteString("#### 调用的工具类别：\n")
		sb.WriteString(strings.Join(toolsUsed, ", ") + "\n\n")
	}
	sb.WriteString("#### 状态：\n较早对话已归档压缩，保留后续上下文。")
	return sb.String()
}
