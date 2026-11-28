package agent

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/MobiusQAQ/wb-tui/internal/wb"
)

const MaxToolRounds = 500

type ApprovalPolicy string

const (
	PolicyAsk      ApprovalPolicy = "ask"       // Auto-allow read_file/list_dir; prompt on write_file/bash
	PolicyAutoEdit ApprovalPolicy = "auto-edit" // Auto-allow reads/writes; prompt on bash
	PolicyFullAuto ApprovalPolicy = "full-auto" // Auto-allow all workspace tools
	PolicyStrict   ApprovalPolicy = "strict"    // Prompt on read_file, write_file, bash
)

type PermissionDecision int

const (
	PermDeny PermissionDecision = iota
	PermAllowOnce
	PermAllowSession
)

type PermissionRequest struct {
	ToolCallID string
	ToolName   string
	Title      string
	Args       ToolArgs
	Diff       *DiffSummary
	Reply      chan PermissionDecision
}

type EventKind int

const (
	EventThinkingDelta EventKind = iota
	EventTextDelta
	EventToolStart
	EventToolPermission
	EventToolFinished
	EventRoundAdvance
	EventTurnDone
	EventTurnCancelled
	EventTurnError
)

type Event struct {
	Kind       EventKind
	Delta      string
	ToolCallID string
	ToolName   string
	Title      string
	Args       ToolArgs
	Result     ToolExecResult
	Permission *PermissionRequest
	Round      int
	Err        error
}

type Runner struct {
	mu           sync.Mutex
	alwaysAllow  map[string]bool
	Approval     ApprovalPolicy
}

func NewRunner(policy ApprovalPolicy) *Runner {
	if policy == "" {
		policy = PolicyAsk
	}
	return &Runner{
		alwaysAllow: make(map[string]bool),
		Approval:    policy,
	}
}

func (r *Runner) SetPolicy(policy ApprovalPolicy) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Approval = policy
}

func (r *Runner) ResetSessionApprovals() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.alwaysAllow = make(map[string]bool)
}

func (r *Runner) needsApproval(name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if name == "list_dir" {
		return false
	}
	if r.alwaysAllow[name] {
		return false
	}
	switch r.Approval {
	case PolicyFullAuto:
		return false
	case PolicyAutoEdit:
		return name == "bash" || name == "shell"
	case PolicyStrict:
		return name == "read_file" || name == "write_file" || name == "bash" || name == "shell"
	default: // PolicyAsk
		return name == "write_file" || name == "bash" || name == "shell"
	}
}

func (r *Runner) allowForSession(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.alwaysAllow[name] = true
}

func windowMessages(msgs []wb.Message) []wb.Message {
	var systems, rest []wb.Message
	for _, m := range msgs {
		if m.Role == "system" {
			systems = append(systems, m)
		} else {
			rest = append(rest, m)
		}
	}
	if len(rest) > 80 {
		rest = rest[len(rest)-80:]
	}
	for len(rest) > 0 && rest[0].Role == "tool" {
		rest = rest[1:]
	}
	out := make([]wb.Message, 0, len(systems)+len(rest))
	out = append(out, systems...)
	out = append(out, rest...)
	return out
}

func EnsureWorkspaceSystemPrompt(session *wb.Session, roots []string) {
	content := WorkspaceBrief(roots) + "\n不要编造文件内容。能回答时就停止调用工具。用用户使用的语言回复。"
	if len(session.Messages) > 0 && session.Messages[0].Role == "system" {
		session.Messages[0].Content = content
	} else {
		session.Messages = append([]wb.Message{{Role: "system", Content: content}}, session.Messages...)
	}
}

func (r *Runner) RunTurn(ctx context.Context, session *wb.Session, roots []string, events chan<- Event) {
	defer close(events)

	EnsureWorkspaceSystemPrompt(session, roots)
	var planNote []wb.Message
	tools := AllTools()
	if session.Mode == "plan" {
		planNote = []wb.Message{{
			Role:    "system",
			Content: "Plan mode is active. Do not modify files or run commands. Read the project and answer with a plan.",
		}}
		tools = PlanTools()
	}

	for round := 0; round < MaxToolRounds; round++ {
		if ctx.Err() != nil {
			events <- Event{Kind: EventTurnCancelled}
			return
		}
		events <- Event{Kind: EventRoundAdvance, Round: round + 1}

		msgs := windowMessages(append(append([]wb.Message{}, planNote...), session.Messages...))
		streamed := false
		res, err := wb.CompleteChat(ctx, wb.ChatOptions{
			Messages:  msgs,
			Model:     session.Model,
			Effort:    session.Effort,
			Tools:     tools,
			SessionID: session.ID,
			TimeoutMs: wb.ChatTimeoutMs,
			OnDelta: func(d string) {
				streamed = true
				events <- Event{Kind: EventTextDelta, Delta: d}
			},
			OnReasoning: func(d string) {
				events <- Event{Kind: EventThinkingDelta, Delta: d}
			},
		})
		if err != nil {
			if errors.Is(err, context.Canceled) || ctx.Err() != nil {
				events <- Event{Kind: EventTurnCancelled}
			} else {
				events <- Event{Kind: EventTurnError, Err: err}
			}
			return
		}

		if len(res.ToolCalls) == 0 {
			text := res.Text
			if text != "" && !streamed {
				events <- Event{Kind: EventTextDelta, Delta: text}
			}
			done := wb.Message{
				Role:      "assistant",
				Content:   text,
				Reasoning: res.Reasoning,
			}
			session.Messages = append(session.Messages, done)
			session.UpdatedAt = time.Now().UnixMilli()
			_ = wb.SaveSession(session)
			events <- Event{Kind: EventTurnDone}
			return
		}

		var tcList []wb.ToolCall
		for _, tc := range res.ToolCalls {
			tcList = append(tcList, wb.ToolCall{
				ID:   tc.ID,
				Type: "function",
				Function: wb.FunctionCall{
					Name:      tc.Name,
					Arguments: tc.Arguments,
				},
			})
		}
		session.Messages = append(session.Messages, wb.Message{
			Role:      "assistant",
			Content:   res.Text,
			ToolCalls: tcList,
			Reasoning: res.Reasoning,
		})

		for _, tc := range res.ToolCalls {
			if ctx.Err() != nil {
				events <- Event{Kind: EventTurnCancelled}
				return
			}
			args := ParseToolArgs(tc.Arguments)
			title := ToolTitle(tc.Name, args)
			events <- Event{
				Kind:       EventToolStart,
				ToolCallID: tc.ID,
				ToolName:   tc.Name,
				Title:      title,
				Args:       args,
			}

			var toolOutput string
			allowed := true
			if r.needsApproval(tc.Name) {
				var diffPtr *DiffSummary
				if tc.Name == "write_file" {
					if d, abs := PreviewWriteDiff(roots, args.Path, args.Content); abs != "" {
						diffPtr = &d
					}
				}
				replyCh := make(chan PermissionDecision, 1)
				events <- Event{
					Kind:       EventToolPermission,
					ToolCallID: tc.ID,
					ToolName:   tc.Name,
					Title:      title,
					Args:       args,
					Permission: &PermissionRequest{
						ToolCallID: tc.ID,
						ToolName:   tc.Name,
						Title:      title,
						Args:       args,
						Diff:       diffPtr,
						Reply:      replyCh,
					},
				}
				select {
				case dec := <-replyCh:
					switch dec {
					case PermAllowSession:
						r.allowForSession(tc.Name)
						allowed = true
					case PermAllowOnce:
						allowed = true
					default:
						allowed = false
					}
				case <-ctx.Done():
					events <- Event{Kind: EventTurnCancelled}
					return
				}
			}

			if !allowed {
				toolOutput = "用户拒绝了这次工具调用。"
				events <- Event{
					Kind:       EventToolFinished,
					ToolCallID: tc.ID,
					ToolName:   tc.Name,
					Title:      title,
					Result:     ToolExecResult{Output: toolOutput, Preview: "Rejected by user", Err: errors.New("rejected")},
				}
			} else {
				execRes := ExecuteTool(ctx, roots, tc.Name, args)
				if errors.Is(execRes.Err, context.Canceled) || ctx.Err() != nil {
					events <- Event{Kind: EventTurnCancelled}
					return
				}
				toolOutput = execRes.Output
				events <- Event{
					Kind:       EventToolFinished,
					ToolCallID: tc.ID,
					ToolName:   tc.Name,
					Title:      title,
					Result:     execRes,
				}
			}

			session.Messages = append(session.Messages, wb.Message{
				Role:       "tool",
				ToolCallID: tc.ID,
				Content:    toolOutput,
			})
		}

		session.UpdatedAt = time.Now().UnixMilli()
		_ = wb.SaveSession(session)
	}

	limitMsg := fmt.Sprintf("已达到单轮 %d 次模型调用上限，先停在这里。再发一条消息可以接着做。", MaxToolRounds)
	events <- Event{Kind: EventTextDelta, Delta: limitMsg}
	session.Messages = append(session.Messages, wb.Message{Role: "assistant", Content: limitMsg})
	session.UpdatedAt = time.Now().UnixMilli()
	_ = wb.SaveSession(session)
	events <- Event{Kind: EventTurnDone}
}
