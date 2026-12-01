package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/MobiusQAQ/wb-tui/internal/wb"
)

var (
	MaxToolRounds     = DefaultMaxToolRounds
	ContextWindowMsgs = DefaultContextWindowMsgs

	// ContextWindowMsgsBudgeted is the message-count floor used when a token
	// budget is active (the budget, not the count, should be the real limit).
	ContextWindowMsgsBudgeted = DefaultContextWindowMsgsBudgeted

	// ContextBudgetTokens caps how many tokens one model request may carry.
	// Counting messages alone is not enough: two 8k-rune tool results blow past
	// any sane window while still being "80 messages". See windowMessages.
	ContextBudgetTokens = DefaultContextBudgetTokens

	// AutoCompactThresholdTokens is the fallback threshold used when no model
	// window is known. With a window it is replaced by share-of-window ratios.
	AutoCompactThresholdTokens = DefaultAutoCompactThresholdTokens

	// CompactPreSendRatio / CompactMidTurnRatio drive compaction from the model
	// window: compact before a turn past the first, during a turn past the second.
	CompactPreSendRatio = DefaultCompactPreSendRatio
	CompactMidTurnRatio = DefaultCompactMidTurnRatio

	// CompactTokenCap caps one summarisation call (see DefaultCompactTokenCap).
	CompactTokenCap = DefaultCompactTokenCap

	// ModelWindowTokens is the context window of the active model, pushed in by
	// the TUI from the model profile.
	ModelWindowTokens = DefaultModelWindowTokens

	// ExploreWarnRounds / ExploreHardRounds drive the "stop exploring" reminder.
	ExploreWarnRounds = DefaultExploreWarnRounds
	ExploreHardRounds = DefaultExploreHardRounds

	// AutoCompactEnabled turns the pre-turn compaction on. Tests disable it.
	AutoCompactEnabled = true
)

// Budget-pass tuning.
const (
	// keepRecentMessages is never dropped by the token budget pass; the model
	// always sees the tail of the conversation verbatim.
	keepRecentMessages = 6
	// elidedToolOutputRunes is what an old tool result is shrunk to once the
	// budget is exceeded.
	elidedToolOutputRunes = 600

	// Exploration reminder: after this many rounds without any file mutation, nudge
	// the model to land a deliverable instead of browsing forever. 0 disables it.
	DefaultExploreWarnRounds = 8
	DefaultExploreHardRounds = 16

	// Compaction costs a full model call over the middle of the transcript, so it
	// must not run on every round: require this many rounds since the last one
	// and this much regrowth on top of the post-compaction size. Testing with a
	// deliberately low threshold produced 60 model calls for a 10-file read
	// because each compaction forgot which files were already processed.
	compactCooldownRounds = 3
	compactRegrowthPct    = 25
)

type ApprovalPolicy string

const (
	PolicyAsk      ApprovalPolicy = "ask"       // Auto-allow read_file/list_dir; prompt on write_file/bash
	PolicyAutoEdit ApprovalPolicy = "auto-edit" // Auto-allow reads/writes; prompt on bash
	PolicyFullAuto ApprovalPolicy = "full-auto" // Auto-allow all workspace tools
	PolicyTurbo    ApprovalPolicy = "turbo"     // Auto-approve everything and bypass workspace path boundaries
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
	EventAutoCompacted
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
	Usage      *wb.UsageInfo
	Err        error
	Compact    *CompactResult
}

type Runner struct {
	mu           sync.Mutex
	alwaysAllow  map[string]bool
	snapshots    []EditSnapshot
	Approval     ApprovalPolicy
	CustomSystem string

	// Per-turn anti-loop bookkeeping: repeated identical calls and cached results
	// of pure read tools (invalidated as soon as anything mutates the workspace).
	callCounts map[string]int
	readCache  map[string]string
	mutated    bool
}

func NewRunner(policy ApprovalPolicy) *Runner {
	if policy == "" {
		policy = PolicyAsk
	}
	return &Runner{
		alwaysAllow: make(map[string]bool),
		Approval:    policy,
		callCounts:  make(map[string]int),
		readCache:   make(map[string]string),
	}
}

func (r *Runner) SetPolicy(policy ApprovalPolicy) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Approval = policy
}

// currentPolicy reads the active policy under lock for tool execution.
func (r *Runner) currentPolicy() ApprovalPolicy {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.Approval
}

func (r *Runner) ResetSessionApprovals() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.alwaysAllow = make(map[string]bool)
	r.snapshots = nil
}

func (r *Runner) RecordSnapshot(snap *EditSnapshot) {
	if snap == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.snapshots = append(r.snapshots, *snap)
}

func (r *Runner) SnapshotCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.snapshots)
}

// UndoLastEdit restores the most recent file modification made via write_file.
func (r *Runner) UndoLastEdit() (string, error) {
	r.mu.Lock()
	if len(r.snapshots) == 0 {
		r.mu.Unlock()
		return "", fmt.Errorf("当前会话没有可回滚的文件修改")
	}
	snap := r.snapshots[len(r.snapshots)-1]
	r.snapshots = r.snapshots[:len(r.snapshots)-1]
	r.mu.Unlock()

	if !snap.Existed {
		if err := os.Remove(snap.Path); err != nil && !os.IsNotExist(err) {
			return "", fmt.Errorf("回滚删除 %s 失败: %w", snap.Path, err)
		}
		return "已回滚（删除新建文件）: " + snap.Path, nil
	}
	if err := os.WriteFile(snap.Path, snap.PrevBytes, 0o644); err != nil {
		return "", fmt.Errorf("回滚恢复 %s 失败: %w", snap.Path, err)
	}
	return "已回滚恢复文件: " + snap.Path, nil
}

func GitDiffOverview(root string) string {
	if root == "" {
		return "未指定工作区目录"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	statusCmd := exec.CommandContext(ctx, "git", "status", "--short")
	statusCmd.Dir = root
	statusOut, err := statusCmd.CombinedOutput()
	if err != nil {
		return "当前目录不是 Git 仓库或无法调用 git: " + strings.TrimSpace(DecodeConsoleText(statusOut))
	}
	diffCmd := exec.CommandContext(ctx, "git", "diff", "--stat")
	diffCmd.Dir = root
	diffOut, _ := diffCmd.CombinedOutput()

	statusStr := strings.TrimSpace(DecodeConsoleText(statusOut))
	diffStr := strings.TrimSpace(DecodeConsoleText(diffOut))
	if statusStr == "" && diffStr == "" {
		return "工作区干净，没有未提交的 Git 变更。"
	}
	var sb strings.Builder
	if statusStr != "" {
		sb.WriteString("Git 状态:\n")
		sb.WriteString(statusStr)
	}
	if diffStr != "" {
		if sb.Len() > 0 {
			sb.WriteString("\n\n")
		}
		sb.WriteString("Diff 统计:\n")
		sb.WriteString(diffStr)
	}
	return sb.String()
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
	case PolicyFullAuto, PolicyTurbo:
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

// windowMessages decides what actually goes to the model: the last
// ContextWindowMsgs non-system messages, trimmed further until the request fits
// in ContextBudgetTokens. Historical tool output is elided first (stub keeps the
// shape, drops the bytes), then the oldest exchanges are dropped. The tail is
// never touched, so the current turn always stays intact.
func windowMessages(msgs []wb.Message) []wb.Message {
	msgs = wb.SanitizeMessages(msgs)
	var systems, rest []wb.Message
	for _, m := range msgs {
		if m.Role == "system" {
			systems = append(systems, m)
		} else {
			rest = append(rest, m)
		}
	}
	// Two gates, and the token budget is meant to be the binding one: when it is
	// active, the message count only acts as a safety net.
	if n := effectiveMsgWindow(); n > 0 && len(rest) > n {
		rest = rest[len(rest)-n:]
	}
	rest = trimLeadingToolMessages(rest)
	rest = enforceTokenBudget(rest)
	out := make([]wb.Message, 0, len(systems)+len(rest))
	out = append(out, systems...)
	out = append(out, rest...)
	return out
}

// EffectiveMsgWindow exposes the message-count cap for display.
func EffectiveMsgWindow() int { return effectiveMsgWindow() }

// effectiveMsgWindow returns the message-count cap for this request.
func effectiveMsgWindow() int {
	n := ContextWindowMsgs
	if ContextBudgetTokens > 0 && ContextWindowMsgsBudgeted > n {
		n = ContextWindowMsgsBudgeted
	}
	return n
}

func trimLeadingToolMessages(rest []wb.Message) []wb.Message {
	for len(rest) > 0 && rest[0].Role == "tool" {
		rest = rest[1:]
	}
	return rest
}

// enforceTokenBudget shrinks rest in place-ish (value copies) until it fits.
func enforceTokenBudget(rest []wb.Message) []wb.Message {
	budget := ContextBudgetTokens
	if budget <= 0 || len(rest) == 0 {
		return rest
	}
	if wb.EstimateMessagesTokens(rest) <= budget {
		return rest
	}

	// Stage 1: elide old tool results, oldest first, one at a time.
	for i := 0; i < len(rest)-keepRecentMessages; i++ {
		if wb.EstimateMessagesTokens(rest) <= budget {
			return rest
		}
		if rest[i].Role == "assistant" {
			elideOldToolArgs(&rest[i])
			continue
		}
		if rest[i].Role != "tool" {
			continue
		}
		txt, ok := rest[i].Content.(string)
		if !ok || len([]rune(txt)) <= elidedToolOutputRunes {
			continue
		}
		rest[i].Content = elideToolOutput(txt)
	}

	// Stage 2: drop the oldest messages, keeping the recent tail verbatim.
	for len(rest) > keepRecentMessages && wb.EstimateMessagesTokens(rest) > budget {
		rest = trimLeadingToolMessages(rest[1:])
	}
	return rest
}

// elideOldToolArgs shrinks a historical tool call's arguments. Inline multi-KB
// scripts were the single biggest prompt consumer after tool output (27% of one
// measured request), and the model only needs to know a call happened, not its
// exact bytes, once it is several rounds old.
func elideOldToolArgs(m *wb.Message) {
	if len(m.ToolCalls) == 0 {
		return
	}
	changed := false
	calls := make([]wb.ToolCall, len(m.ToolCalls))
	copy(calls, m.ToolCalls)
	for i := range calls {
		if len([]rune(calls[i].Function.Arguments)) > elidedToolOutputRunes {
			calls[i].Function.Arguments = `{"_elided":"历史工具调用参数已省略"}`
			changed = true
		}
	}
	if changed {
		m.ToolCalls = calls
	}
}

// elideToolOutput keeps the head of a tool result plus an explicit marker, so the
// model knows it is looking at a cut-down result and can re-read the source
// instead of assuming the data was complete.
func elideToolOutput(txt string) string {
	runes := []rune(txt)
	kept := string(runes[:elidedToolOutputRunes])
	return kept + fmt.Sprintf("\n\n…[已省略 %d 字符的历史工具输出；如需完整内容请重新读取]", len(runes)-elidedToolOutputRunes)
}

// ResolveSystemArg resolves `-s` value, supporting `@path/to/file` without truncation.
func ResolveSystemArg(val string) (string, error) {
	if !strings.HasPrefix(val, "@") {
		return val, nil
	}
	p := strings.TrimSpace(val[1:])
	if p == "" {
		return "", fmt.Errorf("空的系统提示文件路径")
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return "", fmt.Errorf("读取系统提示文件 %s 失败: %w", p, err)
	}
	return strings.TrimSpace(DecodeConsoleText(data)), nil
}

// ExtraSystemPrompt loads an untruncated custom/plugin system prompt from
// explicit CLI value, WORKBUDDY_TUI_SYSTEM, or ~/.workbuddy-cli/{tui-system,god-mode-lite,god-mode}.md.
func ExtraSystemPrompt(custom string) string {
	if strings.TrimSpace(custom) != "" {
		return strings.TrimSpace(custom)
	}
	path := strings.TrimSpace(os.Getenv("WORKBUDDY_TUI_SYSTEM"))
	if path == "" {
		cliHome := wb.CliHome()
		for _, name := range []string{"tui-system.md", "god-mode-lite.md", "god-mode.md"} {
			p := filepath.Join(cliHome, name)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				path = p
				break
			}
		}
	}
	if path == "" {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(DecodeConsoleText(data))
}

func EnsureWorkspaceSystemPrompt(session *wb.Session, roots []string, customSystem string) {
	content := WorkspaceBrief(roots) + "\n不要编造文件内容。能回答时就停止调用工具。用用户使用的语言回复。"
	if extra := ExtraSystemPrompt(customSystem); extra != "" {
		content += "\n\n" + extra
	}
	if len(session.Messages) > 0 && session.Messages[0].Role == "system" {
		session.Messages[0].Content = content
	} else {
		session.Messages = append([]wb.Message{{Role: "system", Content: content}}, session.Messages...)
	}
}

func finishCancelledTools(session *wb.Session, calls []wb.ParsedToolCall, startIdx int) error {
	for i := startIdx; i < len(calls); i++ {
		session.Messages = append(session.Messages, wb.Message{
			Role:       "tool",
			ToolCallID: calls[i].ID,
			Content:    "用户取消了这次工具调用。",
		})
	}
	session.UpdatedAt = time.Now().UnixMilli()
	return wb.SaveSession(session)
}

func recordTurnUsage(session *wb.Session, msgs []wb.Message, res *wb.CompletionResult) *wb.UsageInfo {
	var u *wb.UsageInfo
	if res != nil && res.Usage != nil && (res.Usage.TotalTokens > 0 || res.Usage.PromptTokens > 0) {
		u = res.Usage
		u.Estimated = false
	} else {
		pTok := wb.EstimateMessagesTokens(msgs)
		cTok := 0
		if res != nil {
			cTok = wb.EstimateTokens(res.Text) + wb.EstimateTokens(res.Reasoning)
			for _, tc := range res.ToolCalls {
				cTok += wb.EstimateTokens(tc.Name) + wb.EstimateTokens(tc.Arguments)
			}
		}
		if pTok < 1 && len(msgs) > 0 {
			pTok = 1
		}
		u = &wb.UsageInfo{
			PromptTokens:     pTok,
			CompletionTokens: cTok,
			TotalTokens:      pTok + cTok,
			Estimated:        true,
		}
	}
	if session.Stats == nil {
		session.Stats = &wb.SessionStats{}
	}
	session.Stats.PromptTokens += u.PromptTokens
	session.Stats.CompletionTokens += u.CompletionTokens
	session.Stats.TotalTokens += u.TotalTokens
	session.Stats.LastContextTokens = u.PromptTokens + u.CompletionTokens
	session.Stats.Turns++
	return u
}

// resetTurnTracking clears the per-turn repeat bookkeeping.
func (r *Runner) resetTurnTracking() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.callCounts = make(map[string]int)
	r.readCache = make(map[string]string)
	r.mutated = false
}

func callSignature(name, args string) string { return name + "\x00" + args }

// noteCall records the call and caches pure reads so a repeat can be answered
// without re-executing. Anything that can mutate the workspace invalidates it.
func (r *Runner) noteCall(name, args, output string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.callCounts == nil {
		r.callCounts = make(map[string]int)
	}
	if r.readCache == nil {
		r.readCache = make(map[string]string)
	}
	sig := callSignature(name, args)
	r.callCounts[sig]++
	if isPureRead(name) {
		r.readCache[sig] = output
		return
	}
	r.mutated = true
	r.readCache = make(map[string]string)
}

// cachedRead returns a previous identical pure-read result, if nothing has
// mutated the workspace since.
func (r *Runner) cachedRead(name, args string) (string, bool) {
	if !isPureRead(name) {
		return "", false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.mutated {
		return "", false
	}
	out, ok := r.readCache[callSignature(name, args)]
	return out, ok
}

// decorateRepeat warns the model when it repeats a command verbatim, which is the
// usual shape of a stuck loop (the same extraction/grep fired six times).
func (r *Runner) decorateRepeat(name, args, output string) string {
	r.mu.Lock()
	n := r.callCounts[callSignature(name, args)]
	r.mu.Unlock()
	if n < 2 || isPureRead(name) {
		return output
	}
	return fmt.Sprintf("[注意：本次 %s 调用与本轮第 %d 次完全相同，已重复 %d 次。若结果没有变化，请换方法或直接基于现有结果继续。]\n%s",
		name, n-1, n, output)
}

func isPureRead(name string) bool {
	return name == "read_file" || name == "list_dir"
}

// bashMutatingVerbs are commands that write something. Read-only exploration
// (grep, Get-Content, ls, git status) must not count as progress, otherwise the
// reminder never fires in exactly the sessions that need it.
var bashMutatingVerbs = map[string]bool{
	"cp": true, "mv": true, "rm": true, "del": true, "erase": true,
	"mkdir": true, "md": true, "touch": true, "tee": true, "unzip": true,
	"tar": true, "install": true, "set-content": true, "add-content": true,
	"out-file": true, "new-item": true, "remove-item": true,
	"copy-item": true, "move-item": true,
}

// bashLooksMutating reports whether a shell command can change the workspace.
// Verbs are only matched in command position, otherwise "cmd /c ..." would match
// the "md" alias, and redirects are matched after stripping stream plumbing.
func bashLooksMutating(command string) bool {
	lower := strings.ToLower(command)

	probe := lower
	for _, noise := range []string{"2>&1", "1>&2", ">&2", "2>&", "->", "=>", ">="} {
		probe = strings.ReplaceAll(probe, noise, "")
	}
	if strings.Contains(probe, ">") {
		return true
	}

	segments := strings.FieldsFunc(probe, func(r rune) bool {
		return r == ';' || r == '|' || r == '&' || r == '\n' || r == '(' || r == ')'
	})
	for _, seg := range segments {
		words := strings.Fields(seg)
		if len(words) == 0 {
			continue
		}
		i := 0
		// Skip launchers and their flags: cmd /c ..., powershell -Command ...
		for i < len(words) && (words[i] == "cmd" || words[i] == "powershell" || words[i] == "pwsh" || words[i] == "sudo") {
			i++
		}
		if i < len(words) && (words[i] == "/c" || words[i] == "-c" || words[i] == "-command") {
			i++
		}
		if i >= len(words) {
			continue
		}
		verb := strings.TrimSuffix(words[i], ".exe")
		if bashMutatingVerbs[verb] {
			return true
		}
		switch verb {
		case "sed":
			if strings.Contains(strings.Join(words, " "), "-i") {
				return true
			}
		case "git":
			if i+1 < len(words) {
				switch words[i+1] {
				case "apply", "commit", "checkout", "reset", "clean", "restore":
					return true
				}
			}
		case "npm", "pnpm", "yarn":
			if i+1 < len(words) && (words[i+1] == "i" || words[i+1] == "install" || words[i+1] == "add") {
				return true
			}
		case "pip", "pip3":
			if i+1 < len(words) && words[i+1] == "install" {
				return true
			}
		}
	}
	return false
}

// advanceIdle updates the "rounds without a write" counter.
func advanceIdle(idle int, mutated bool) int {
	if mutated {
		return 0
	}
	return idle + 1
}

// explorationNote returns the transient system reminder for this round, or "".
func explorationNote(idleRounds int, mode string) string {
	if mode == "plan" || ExploreWarnRounds <= 0 || idleRounds < ExploreWarnRounds {
		return ""
	}
	if ExploreHardRounds > 0 && idleRounds >= ExploreHardRounds {
		return fmt.Sprintf("已连续 %d 轮只做读取/查询、没有任何文件改动。现在必须二选一：立刻用 write_file/edit 落地产物，或把当前结论与缺失信息说明给用户并结束本回合，不要再发起新的探查。", idleRounds)
	}
	if idleRounds%4 != 0 {
		return ""
	}
	return fmt.Sprintf("提示：已连续 %d 轮没有任何写操作。信息若已够用，请先落地文件；避免继续无目的探索。", idleRounds)
}

// maybeAutoCompact keeps long sessions from degrading. Without it the stored
// history grows without bound, every request re-sends it, and once the payload
// passes the provider window the server silently truncates the middle of the
// conversation — the model then "forgets" what it just did and starts repeating
// the same tool call. Compacting up front keeps each turn recoverable.
// maybeAutoCompact compacts when the history is over the threshold and has grown
// enough since the last compaction. baseline is the post-compaction token count
// (0 when nothing has been compacted in this turn); the returned value is the new
// baseline, so callers can enforce the cooldown across rounds.
func maybeAutoCompact(ctx context.Context, session *wb.Session, roots []string, events chan<- Event, baseline int, midTurn bool) (bool, int) {
	over := shouldAutoCompact(session)
	if midTurn {
		over = shouldAutoCompactMidTurn(session)
	}
	if ctx.Err() != nil || !over {
		return false, baseline
	}
	if !shouldRecompact(wb.EstimateMessagesTokens(session.Messages), baseline) {
		return false, baseline
	}
	res, err := CompactContext(ctx, session, "", roots)
	if err != nil || res == nil {
		return false, baseline
	}
	events <- Event{Kind: EventAutoCompacted, Compact: res}
	return true, res.NewTokens
}

// shouldRecompact guards against compaction thrash: once compacted, wait until
// the transcript has grown compactRegrowthPct over the new baseline.
func shouldRecompact(est, baseline int) bool {
	if baseline <= 0 {
		return true
	}
	return est >= baseline+baseline*compactRegrowthPct/100
}

// compactThreshold turns a share-of-window ratio into an absolute token
// threshold, bounded by CompactTokenCap and floored so we never compact a history
// that still fits comfortably in a couple of requests.
func compactThreshold(ratio float64) int {
	if ModelWindowTokens <= 0 || ratio <= 0 {
		return AutoCompactThresholdTokens
	}
	t := int(float64(ModelWindowTokens) * ratio)
	if CompactTokenCap > 0 && t > CompactTokenCap {
		t = CompactTokenCap
	}
	if floor := 2 * ContextBudgetTokens; floor > 0 && t < floor {
		t = floor
	}
	if t < 8000 {
		t = 8000
	}
	return t
}

// CompactThresholdPre / CompactThresholdMid expose the effective thresholds so the
// TUI can show what will actually happen (config, env and window all applied).
func CompactThresholdPre() int { return compactThreshold(CompactPreSendRatio) }
func CompactThresholdMid() int { return compactThreshold(CompactMidTurnRatio) }

// shouldAutoCompact answers "is the stored history big enough to summarise
// before this turn".
func shouldAutoCompact(session *wb.Session) bool {
	return shouldCompactAt(session, compactThreshold(CompactPreSendRatio))
}

// shouldAutoCompactMidTurn is the same question during a turn, where the model is
// allowed to accumulate more before another pass.
func shouldAutoCompactMidTurn(session *wb.Session) bool {
	return shouldCompactAt(session, compactThreshold(CompactMidTurnRatio))
}

func shouldCompactAt(session *wb.Session, threshold int) bool {
	if !AutoCompactEnabled || session == nil || threshold <= 0 {
		return false
	}
	if len(session.Messages) <= keepRecentMessages*2 {
		return false
	}
	return wb.EstimateMessagesTokens(session.Messages) > threshold
}

func (r *Runner) RunTurn(ctx context.Context, session *wb.Session, roots []string, events chan<- Event) {
	defer close(events)
	// A panic inside the agent goroutine used to kill the whole TUI (it is not
	// recovered by the UI loop). Turn it into a normal error event instead.
	defer func() {
		if p := recover(); p != nil {
			events <- Event{Kind: EventTurnError, Err: fmt.Errorf("内部错误（已拦截崩溃）: %v", p)}
		}
	}()

	EnsureWorkspaceSystemPrompt(session, roots, r.CustomSystem)
	var planNote []wb.Message
	tools := AllTools()
	if session.Mode == "plan" {
		planNote = []wb.Message{{
			Role:    "system",
			Content: "Plan mode is active. Do not modify files or run commands. Read the project and answer with a plan.",
		}}
		tools = PlanTools()
	}

	r.resetTurnTracking()

	var lastUsage *wb.UsageInfo
	compactBaseline := 0
	lastCompactRound := 0
	idleRounds := 0
	snapshotsAtRoundStart := r.SnapshotCount()
	if ok, base := maybeAutoCompact(ctx, session, roots, events, 0, false); ok {
		compactBaseline = base
	}
	for round := 0; round < MaxToolRounds; round++ {
		if ctx.Err() != nil {
			events <- Event{Kind: EventTurnCancelled}
			return
		}
		// Long turns can add tens of thousands of tokens of tool output between
		// rounds; re-check the stored history instead of only before the turn,
		// but respect the cooldown so compaction itself does not dominate.
		if round > 0 && round-lastCompactRound >= compactCooldownRounds {
			if ok, base := maybeAutoCompact(ctx, session, roots, events, compactBaseline, true); ok {
				compactBaseline = base
				lastCompactRound = round
			}
		}
		events <- Event{Kind: EventRoundAdvance, Round: round + 1}

		msgs := windowMessages(append(append([]wb.Message{}, planNote...), session.Messages...))
		// Transient: injected into this request only, never persisted into the
		// session, and applied after windowing so the budget cannot trim it away.
		if note := explorationNote(idleRounds, session.Mode); note != "" {
			msgs = append(msgs, wb.Message{Role: "system", Content: note})
		}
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

		lastUsage = recordTurnUsage(session, msgs, res)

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
			if err := wb.SaveSession(session); err != nil {
				events <- Event{Kind: EventTurnError, Err: fmt.Errorf("保存会话失败: %w", err)}
				return
			}
			events <- Event{Kind: EventTurnDone, Usage: lastUsage}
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

		roundMutated := false
		for idx, tc := range res.ToolCalls {
			if ctx.Err() != nil {
				if err := finishCancelledTools(session, res.ToolCalls, idx); err != nil {
					events <- Event{Kind: EventTurnError, Err: fmt.Errorf("保存取消工具状态失败: %w", err)}
					return
				}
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
			// Plan mode is read-only by contract. Hiding the mutating tools from
			// the schema was not enough: a hallucinated (or injected) write_file /
			// bash call still executed, and under full-auto/turbo without any
			// permission prompt.
			planBlocked := session.Mode == "plan" && planModeForbids(tc.Name)
			allowed := !planBlocked
			if !planBlocked && r.needsApproval(tc.Name) {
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
					if err := finishCancelledTools(session, res.ToolCalls, idx); err != nil {
						events <- Event{Kind: EventTurnError, Err: fmt.Errorf("保存取消工具状态失败: %w", err)}
						return
					}
					events <- Event{Kind: EventTurnCancelled}
					return
				}
			}

			if !allowed {
				preview := "Rejected by user"
				rejectErr := errors.New("rejected")
				toolOutput = "用户拒绝了这次工具调用。"
				if planBlocked {
					preview = "Blocked by plan mode"
					rejectErr = errors.New("plan mode")
					toolOutput = "Plan 模式不允许修改文件或执行命令，请只输出计划/建议，等用户切换 /mode default 后再动手。"
				}
				events <- Event{
					Kind:       EventToolFinished,
					ToolCallID: tc.ID,
					ToolName:   tc.Name,
					Title:      title,
					Result:     ToolExecResult{Output: toolOutput, Preview: preview, Err: rejectErr},
				}
			} else if cached, ok := r.cachedRead(tc.Name, tc.Arguments); ok {
				// Identical pure-read with nothing mutated since: reuse the result
				// instead of paying for another round trip and another copy of the
				// same bytes in the transcript.
				toolOutput = cached
				events <- Event{
					Kind:       EventToolFinished,
					ToolCallID: tc.ID,
					ToolName:   tc.Name,
					Title:      title,
					Result:     ToolExecResult{Output: cached, Preview: "unchanged (cached)"},
				}
			} else {
				execRes := ExecuteTool(ctx, roots, tc.Name, args, r.currentPolicy())
				if errors.Is(execRes.Err, context.Canceled) || ctx.Err() != nil {
					if err := finishCancelledTools(session, res.ToolCalls, idx); err != nil {
						events <- Event{Kind: EventTurnError, Err: fmt.Errorf("保存取消工具状态失败: %w", err)}
						return
					}
					events <- Event{Kind: EventTurnCancelled}
					return
				}
				if execRes.Snapshot != nil {
					r.RecordSnapshot(execRes.Snapshot)
					roundMutated = true
				}
				if (tc.Name == "bash" || tc.Name == "shell") && bashLooksMutating(args.Command) {
					roundMutated = true
				}
				r.noteCall(tc.Name, tc.Arguments, execRes.Output)
				toolOutput = r.decorateRepeat(tc.Name, tc.Arguments, execRes.Output)
				execRes.Output = toolOutput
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

		// A write anywhere in the round (including a bash that edited something)
		// counts as progress; snapshots catch tools that mutated without a pattern.
		if r.SnapshotCount() > snapshotsAtRoundStart {
			roundMutated = true
			snapshotsAtRoundStart = r.SnapshotCount()
		}
		idleRounds = advanceIdle(idleRounds, roundMutated)

		session.UpdatedAt = time.Now().UnixMilli()
		if err := wb.SaveSession(session); err != nil {
			events <- Event{Kind: EventTurnError, Err: fmt.Errorf("保存会话失败: %w", err)}
			return
		}
	}

	limitMsg := fmt.Sprintf("已达到单轮 %d 次模型调用上限，先停在这里。再发一条消息可以接着做。", MaxToolRounds)
	events <- Event{Kind: EventTextDelta, Delta: limitMsg}
	session.Messages = append(session.Messages, wb.Message{Role: "assistant", Content: limitMsg})
	session.UpdatedAt = time.Now().UnixMilli()
	if err := wb.SaveSession(session); err != nil {
		events <- Event{Kind: EventTurnError, Err: fmt.Errorf("保存会话失败: %w", err)}
		return
	}
	events <- Event{Kind: EventTurnDone, Usage: lastUsage}
}

// planModeForbids reports whether a tool mutates state and therefore must be
// refused while session.Mode == "plan".
func planModeForbids(name string) bool {
	switch name {
	case "write_file", "bash", "shell":
		return true
	}
	return false
}
