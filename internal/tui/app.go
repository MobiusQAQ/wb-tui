package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/MobiusQAQ/wb-tui/internal/agent"
	"github.com/MobiusQAQ/wb-tui/internal/wb"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

type Options struct {
	Cwd            string
	AdditionalDirs []string
	Session        *wb.Session
	Model          string
	Effort         string
	Approval       agent.ApprovalPolicy
	Mode           string
	Theme          string
	MouseEnabled   bool
	ShowThinking   bool
	VerboseTools   bool
	CustomSystem   string
}

type itemKind int

const (
	itemUser itemKind = iota
	itemAssistant
	itemTool
	itemNotice
)

type toolStatus int

const (
	toolPending toolStatus = iota
	toolRunning
	toolDone
	toolFailed
)

type transcriptItem struct {
	Kind      itemKind
	Text      string
	Reasoning string
	ToolID    string
	ToolName  string
	Title     string
	Status    toolStatus
	Preview   string
	Output    string
	Diff      *agent.DiffSummary
	IsError   bool
}

type agentEventMsg struct {
	ev agent.Event
}

type agentClosedMsg struct{}

type modelsLoadedMsg struct {
	models []wb.ModelInfo
	source string
	err    error
}

type loginStartedMsg struct {
	challenge *wb.LoginChallenge
	err       error
}

type loginFinishedMsg struct {
	session *wb.AuthSession
	err     error
}

type filesIndexedMsg struct {
	files []string
}

type compactFinishedMsg struct {
	res *agent.CompactResult
	err error
}

type Model struct {
	width  int
	height int
	ready  bool

	theme        Theme
	mouseEnabled bool

	roots   []string
	wsInfo  agent.WorkspaceInfo
	session *wb.Session
	runner  *agent.Runner

	models       []wb.ModelInfo
	modelsSource string
	files        []string

	items              []transcriptItem
	showThinking       bool
	verboseTools       bool
	autoFollow         bool
	ctrlCPendingAt     time.Time
	pendingAttachments []string
	lastUsage          *wb.UsageInfo

	busy          bool
	turnRound     int
	turnStartedAt time.Time
	turnCancel    context.CancelFunc
	turnEvents    <-chan agent.Event
	pendingPerm   *agent.PermissionRequest

	viewport viewport.Model
	composer textarea.Model
	spinner  spinner.Model

	history    []string
	historyIdx int
	draftInput string

	popupMode  string // "", "slash", "file"
	popupIdx   int
	slashItems []SlashCommand
	fileItems  []string

	modal         modalKind
	modalIdx      int
	modalFilter   string
	sessionsList  []*wb.Session
	loginStage    loginStage
	loginAuthURL  string
	loginAPIKey   string
	loginErr      string
	loginCancel   context.CancelFunc

	statusToast string
}

func NewModel(opts Options) Model {
	roots := agent.CollectRoots(opts.Cwd, opts.AdditionalDirs)
	wsInfo := agent.GetWorkspaceInfo(roots)

	sess := opts.Session
	if sess == nil {
		modelID := wb.ResolveModelAlias(opts.Model)
		if modelID == "" {
			modelID = wb.DefaultModel
		}
		mode := opts.Mode
		if mode == "" {
			mode = "default"
		}
		effort, _ := wb.ResolveEffort(modelID, opts.Effort)
		sess = &wb.Session{
			ID:        wb.CreateSessionID(),
			Cwd:       wsInfo.Root,
			Roots:     roots,
			Model:     modelID,
			Effort:    effort,
			Mode:      mode,
			CreatedAt: time.Now().UnixMilli(),
			UpdatedAt: time.Now().UnixMilli(),
		}
	} else {
		if opts.Model != "" {
			sess.Model = wb.ResolveModelAlias(opts.Model)
			sess.Effort = wb.ReconcileEffort(sess.Model, sess.Effort)
		}
		if opts.Effort != "" {
			if eff, errMsg := wb.ResolveEffort(sess.Model, opts.Effort); errMsg == "" {
				sess.Effort = eff
			}
		}
		if opts.Mode != "" {
			sess.Mode = opts.Mode
		}
		if len(roots) > 0 {
			sess.Cwd = roots[0]
			sess.Roots = roots
		}
	}

	ta := textarea.New()
	ta.Placeholder = "输入消息，/ 查看命令，@ 引用工作区文件 (Enter 发送 · Ctrl+J 换行)..."
	ta.ShowLineNumbers = false
	ta.CharLimit = 0
	ta.SetHeight(3)
	ta.SetPromptFunc(2, func(lineIdx int) string {
		if lineIdx == 0 {
			return "› "
		}
		return "  "
	})
	ta.KeyMap.InsertNewline.SetKeys("ctrl+j", "alt+enter", "shift+enter")
	ta.Focus()

	sp := spinner.New()
	sp.Spinner = spinner.MiniDot

	vp := viewport.New(80, 20)
	vp.MouseWheelEnabled = true
	vp.MouseWheelDelta = 3

	th := BuildTheme(opts.Theme)
	sp.Style = th.Accent

	runner := agent.NewRunner(opts.Approval)
	runner.CustomSystem = opts.CustomSystem

	m := Model{
		theme:        th,
		mouseEnabled: opts.MouseEnabled,
		roots:        roots,
		wsInfo:       wsInfo,
		session:      sess,
		runner:       runner,
		models:       wb.StaticModels(),
		modelsSource: "static",
		showThinking: opts.ShowThinking,
		verboseTools: opts.VerboseTools,
		autoFollow:   true,
		viewport:     vp,
		composer:     ta,
		spinner:      sp,
		historyIdx:   -1,
	}
	if len(sess.Messages) > 0 {
		m.replaySession(sess)
	}
	return m
}

func (m *Model) replaySession(sess *wb.Session) {
	m.items = nil
	toolIdxByID := map[string]int{}
	for _, msg := range sess.Messages {
		switch msg.Role {
		case "user":
			txt := wb.MessageText(msg)
			if txt != "" {
				m.items = append(m.items, transcriptItem{Kind: itemUser, Text: txt})
			}
		case "assistant":
			txt := wb.MessageText(msg)
			if txt != "" || msg.Reasoning != "" {
				m.items = append(m.items, transcriptItem{
					Kind:      itemAssistant,
					Text:      txt,
					Reasoning: msg.Reasoning,
				})
			}
			for _, tc := range msg.ToolCalls {
				args := agent.ParseToolArgs(tc.Function.Arguments)
				title := agent.ToolTitle(tc.Function.Name, args)
				toolIdxByID[tc.ID] = len(m.items)
				m.items = append(m.items, transcriptItem{
					Kind:     itemTool,
					ToolID:   tc.ID,
					ToolName: tc.Function.Name,
					Title:    title,
					Status:   toolDone,
				})
			}
		case "tool":
			if idx, ok := toolIdxByID[msg.ToolCallID]; ok {
				out := wb.MessageText(msg)
				m.items[idx].Output = out
				lines := strings.Count(out, "\n") + 1
				m.items[idx].Preview = fmt.Sprintf("%d lines", lines)
			}
		}
	}
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(
		textarea.Blink,
		m.spinner.Tick,
		fetchModelsCmd(),
		indexFilesCmd(m.wsInfo.Root),
	)
}

func fetchModelsCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		res, err := wb.ScanAvailableModels(ctx, false)
		if err != nil {
			return modelsLoadedMsg{err: err}
		}
		if len(res.Models) == 0 {
			return modelsLoadedMsg{models: wb.StaticModels(), source: res.Source}
		}
		return modelsLoadedMsg{models: res.Models, source: res.Source}
	}
}

func indexFilesCmd(root string) tea.Cmd {
	return func() tea.Msg {
		return filesIndexedMsg{files: agent.ListWorkspaceFiles(root, 500)}
	}
}

func waitForAgentEvent(ch <-chan agent.Event) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return agentClosedMsg{}
		}
		return agentEventMsg{ev: ev}
	}
}

func startBrowserLoginCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		ch, err := wb.StartBrowserLogin(ctx)
		return loginStartedMsg{challenge: ch, err: err}
	}
}

func pollBrowserLoginCmd(ctx context.Context, state string) tea.Cmd {
	return func() tea.Msg {
		sess, err := wb.PollBrowserLogin(ctx, state)
		return loginFinishedMsg{session: sess, err: err}
	}
}

func (m *Model) runCompactCmd() tea.Cmd {
	sess := m.session
	customSystem := m.runner.CustomSystem
	roots := m.roots
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		res, err := agent.CompactContext(ctx, sess, customSystem, roots)
		return compactFinishedMsg{res: res, err: err}
	}
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.ready = true
		m.resizeComponents()
		m.refreshViewport()
		return m, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		cmds = append(cmds, cmd)
		if m.busy || (m.modal == modalLogin && m.loginStage == loginBrowserPolling) {
			m.refreshViewport()
		}

	case modelsLoadedMsg:
		if msg.err == nil && len(msg.models) > 0 {
			m.models = msg.models
			m.modelsSource = msg.source
			if len(m.session.Messages) == 0 && m.session.Model == wb.DefaultModel {
				if def := wb.AccountDefaultModel(msg.models); def != "" {
					m.session.Model = def
					m.session.Effort = wb.ReconcileEffort(def, m.session.Effort)
				}
			}
			m.refreshViewport()
		}

	case filesIndexedMsg:
		m.files = msg.files

	case loginStartedMsg:
		if m.modal == modalLogin && m.loginStage == loginBrowserPolling {
			if msg.err != nil {
				m.loginErr = msg.err.Error()
			} else if msg.challenge != nil {
				m.loginAuthURL = msg.challenge.AuthURL
				wb.OpenExternalURL(msg.challenge.AuthURL)
				ctx, cancel := context.WithCancel(context.Background())
				m.loginCancel = cancel
				cmds = append(cmds, pollBrowserLoginCmd(ctx, msg.challenge.State))
			}
		}

	case loginFinishedMsg:
		if m.loginCancel != nil {
			m.loginCancel()
			m.loginCancel = nil
		}
		if msg.err != nil {
			m.loginErr = msg.err.Error()
		} else {
			m.modal = modalNone
			m.loginErr = ""
			who := "WorkBuddy"
			if msg.session != nil && msg.session.Account != nil {
				if msg.session.Account.Nickname != "" {
					who = msg.session.Account.Nickname
				} else if msg.session.Account.UID != "" {
					who = msg.session.Account.UID
				}
			}
			m.addNotice("✓ 登录成功: "+who, false)
			cmds = append(cmds, fetchModelsCmd())
		}

	case agentEventMsg:
		m.handleAgentEvent(msg.ev)
		if m.turnEvents != nil {
			cmds = append(cmds, waitForAgentEvent(m.turnEvents))
		}

	case agentClosedMsg:
		m.busy = false
		m.pendingPerm = nil
		m.turnEvents = nil
		m.turnCancel = nil
		m.resizeComponents()
		m.refreshViewport()

	case compactFinishedMsg:
		m.busy = false
		if msg.err != nil {
			m.addNotice("压缩上下文失败: "+msg.err.Error(), true)
		} else if msg.res != nil {
			m.replaySession(m.session)
			savedTokens := msg.res.OldTokens - msg.res.NewTokens
			if savedTokens < 0 {
				savedTokens = 0
			}
			m.addNotice(fmt.Sprintf("✓ 上下文已压缩：消息从 %d 条精简为 %d 条，预估释放 %d tokens (%s -> %s)",
				msg.res.OldCount, msg.res.NewCount, savedTokens,
				formatTokenCount(msg.res.OldTokens), formatTokenCount(msg.res.NewTokens)), false)
		}
		m.refreshViewport()

	case tea.MouseMsg:
		if m.modal == modalNone && m.mouseEnabled {
			var cmd tea.Cmd
			m.viewport, cmd = m.viewport.Update(msg)
			cmds = append(cmds, cmd)
			m.autoFollow = m.viewport.AtBottom()
		}

	case tea.KeyMsg:
		cmd := m.handleKey(msg)
		if cmd != nil {
			cmds = append(cmds, cmd)
		}
		return m, tea.Batch(cmds...)
	}

	if m.modal == modalNone && m.pendingPerm == nil {
		var cmd tea.Cmd
		m.composer, cmd = m.composer.Update(msg)
		cmds = append(cmds, cmd)
	}
	return m, tea.Batch(cmds...)
}

func (m *Model) handleAgentEvent(ev agent.Event) {
	switch ev.Kind {
	case agent.EventRoundAdvance:
		m.turnRound = ev.Round
	case agent.EventThinkingDelta:
		m.appendAssistantDelta("", ev.Delta)
	case agent.EventTextDelta:
		m.appendAssistantDelta(ev.Delta, "")
	case agent.EventToolStart:
		m.items = append(m.items, transcriptItem{
			Kind:     itemTool,
			ToolID:   ev.ToolCallID,
			ToolName: ev.ToolName,
			Title:    ev.Title,
			Status:   toolRunning,
		})
	case agent.EventToolPermission:
		m.pendingPerm = ev.Permission
		for i := len(m.items) - 1; i >= 0; i-- {
			if m.items[i].Kind == itemTool && m.items[i].ToolID == ev.ToolCallID {
				m.items[i].Status = toolPending
				break
			}
		}
		m.resizeComponents()
	case agent.EventToolFinished:
		if m.pendingPerm != nil && m.pendingPerm.ToolCallID == ev.ToolCallID {
			m.pendingPerm = nil
			m.resizeComponents()
		}
		for i := len(m.items) - 1; i >= 0; i-- {
			if m.items[i].Kind == itemTool && m.items[i].ToolID == ev.ToolCallID {
				if ev.Result.Err != nil && ev.Result.Preview == "Rejected by user" {
					m.items[i].Status = toolFailed
				} else if ev.Result.Err != nil {
					m.items[i].Status = toolFailed
				} else {
					m.items[i].Status = toolDone
				}
				m.items[i].Preview = ev.Result.Preview
				m.items[i].Output = ev.Result.Output
				m.items[i].Diff = ev.Result.Diff
				break
			}
		}
	case agent.EventTurnDone:
		m.busy = false
		m.pendingPerm = nil
		if ev.Usage != nil {
			m.lastUsage = ev.Usage
		}
	case agent.EventTurnCancelled:
		m.busy = false
		m.pendingPerm = nil
		m.addNotice("已取消当前轮次", false)
	case agent.EventTurnError:
		m.busy = false
		m.pendingPerm = nil
		m.addNotice(fmt.Sprintf("请求出错: %v", ev.Err), true)
	}
	m.refreshViewport()
}

func (m *Model) appendAssistantDelta(textDelta, reasonDelta string) {
	if len(m.items) > 0 && m.items[len(m.items)-1].Kind == itemAssistant {
		last := &m.items[len(m.items)-1]
		last.Text += textDelta
		last.Reasoning += reasonDelta
		return
	}
	m.items = append(m.items, transcriptItem{
		Kind:      itemAssistant,
		Text:      textDelta,
		Reasoning: reasonDelta,
	})
}

func (m *Model) addNotice(text string, isErr bool) {
	m.items = append(m.items, transcriptItem{
		Kind:    itemNotice,
		Text:    text,
		IsError: isErr,
	})
	m.refreshViewport()
}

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

	if m.modal != modalNone {
		return m.handleModalKey(msg)
	}

	switch key {
	case "esc":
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

func (m *Model) saveConfig() {
	showT := m.showThinking
	verbT := m.verboseTools
	mouseE := m.mouseEnabled
	_ = wb.SaveTUIConfig(wb.TUIConfig{
		Model:        m.session.Model,
		Effort:       m.session.Effort,
		Approval:     string(m.runner.Approval),
		Mode:         m.session.Mode,
		Theme:        m.theme.Name,
		ShowThinking: &showT,
		VerboseTools: &verbT,
		MouseEnabled: &mouseE,
	})
}

func (m *Model) currentModelSupportsImages() bool {
	for _, mod := range m.models {
		if mod.ID == m.session.Model {
			return mod.SupportsImages
		}
	}
	lower := strings.ToLower(m.session.Model)
	return strings.Contains(lower, "5v") || strings.Contains(lower, "vision") || strings.Contains(lower, "-vl")
}

func (m *Model) switchModel(idOrAlias string) {
	id := wb.ResolveModelAlias(idOrAlias)
	if id == "" {
		return
	}
	m.session.Model = id
	m.session.Effort = wb.ReconcileEffort(id, m.session.Effort)
	m.saveConfig()
	msg := "已切换模型: " + id
	if m.session.Effort != "" {
		msg += " (思考深度: " + m.session.Effort + ")"
	}
	m.addNotice(msg, false)
}

func (m *Model) updatePopups() {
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

func (m *Model) submitComposer() tea.Cmd {
	raw := strings.TrimSpace(m.composer.Value())
	if raw == "" {
		return nil
	}
	m.composer.Reset()
	m.popupMode = ""
	m.historyIdx = -1
	m.resizeComponents()

	if strings.HasPrefix(raw, "/") {
		return m.runSlashCommand(raw)
	}
	if m.busy {
		m.addNotice("上一轮对话仍在进行中，按 Esc 取消后再发送。", true)
		return nil
	}
	if !wb.HasAuth() && !wb.HasWBIPC() {
		m.addNotice("尚未登录 WorkBuddy 且未检测到桌面端 WBIPC，请先执行 /login 登录。", true)
		return nil
	}

	m.history = append(m.history, raw)
	contentPayload, attachedNotes, attachWarnings := ResolveAttachments(raw, m.pendingAttachments, m.roots, m.currentModelSupportsImages())
	m.pendingAttachments = nil
	for _, w := range attachWarnings {
		m.addNotice(w, true)
	}

	if m.session.Title == "" {
		r := []rune(raw)
		if len(r) > 48 {
			m.session.Title = string(r[:48])
		} else {
			m.session.Title = raw
		}
	}
	m.session.Messages = append(m.session.Messages, wb.Message{
		Role:    "user",
		Content: contentPayload,
	})
	m.session.UpdatedAt = time.Now().UnixMilli()
	if err := wb.SaveSession(m.session); err != nil {
		m.addNotice(fmt.Sprintf("保存会话失败: %v", err), true)
	}

	displayText := raw
	if len(attachedNotes) > 0 {
		displayText += "\n[附件: " + strings.Join(attachedNotes, ", ") + "]"
	}
	m.items = append(m.items, transcriptItem{Kind: itemUser, Text: displayText})
	m.autoFollow = true
	m.busy = true
	m.turnRound = 1
	m.turnStartedAt = time.Now()
	m.refreshViewport()

	ctx, cancel := context.WithCancel(context.Background())
	m.turnCancel = cancel
	ch := make(chan agent.Event, 64)
	m.turnEvents = ch

	go m.runner.RunTurn(ctx, m.session, m.roots, ch)
	return waitForAgentEvent(ch)
}

func (m *Model) runSlashCommand(input string) tea.Cmd {
	fields := strings.Fields(strings.TrimSpace(input))
	if len(fields) == 0 {
		return nil
	}
	cmd := strings.ToLower(fields[0])
	arg := ""
	if len(fields) > 1 {
		arg = strings.Join(fields[1:], " ")
	}

	switch cmd {
	case "/quit", "/exit", "/q":
		return tea.Quit
	case "/help", "/?":
		m.modal = modalHelp
		return nil
	case "/clear":
		m.items = nil
		m.refreshViewport()
		return nil
	case "/new":
		if m.busy {
			m.cancelTurn()
		}
		m.session = &wb.Session{
			ID:        wb.CreateSessionID(),
			Cwd:       m.wsInfo.Root,
			Roots:     m.roots,
			Model:     m.session.Model,
			Effort:    m.session.Effort,
			Mode:      m.session.Mode,
			CreatedAt: time.Now().UnixMilli(),
			UpdatedAt: time.Now().UnixMilli(),
		}
		m.runner.ResetSessionApprovals()
		m.items = nil
		m.addNotice("已开启新会话: "+m.session.ID, false)
		return nil
	case "/thinking":
		m.showThinking = !m.showThinking
		m.saveConfig()
		state := "展开"
		if !m.showThinking {
			state = "折叠"
		}
		m.addNotice("思考过程显示: "+state, false)
		return nil
	case "/tools":
		m.verboseTools = !m.verboseTools
		m.saveConfig()
		state := "详细"
		if !m.verboseTools {
			state = "精简"
		}
		m.addNotice("工具输出模式: "+state, false)
		return nil
	case "/mouse":
		m.mouseEnabled = !m.mouseEnabled
		m.viewport.MouseWheelEnabled = m.mouseEnabled
		m.saveConfig()
		if m.mouseEnabled {
			m.addNotice("已开启鼠标滚轮捕获", false)
			return tea.EnableMouseCellMotion
		}
		m.addNotice("已关闭鼠标捕获（可直接用 SSH 终端划词复制）", false)
		return tea.DisableMouse
	case "/theme":
		next := "light"
		if m.theme.Name == "light" {
			next = "dark"
		}
		m.theme = BuildTheme(next)
		m.spinner.Style = m.theme.Accent
		m.saveConfig()
		m.addNotice("已切换主题: "+next, false)
		return nil
	case "/attach":
		if arg == "" {
			if len(m.pendingAttachments) == 0 {
				m.addNotice("用法: /attach <文件路径> 或直接输入 @文件名；当前无待发送附件", false)
			} else {
				m.addNotice("待发送附件: "+strings.Join(m.pendingAttachments, ", ")+"（输入 /attach clear 清空）", false)
			}
			return nil
		}
		if strings.EqualFold(arg, "clear") {
			m.pendingAttachments = nil
			m.addNotice("已清空待发送附件", false)
			return nil
		}
		abs := agent.PathWithinRoots(m.roots, arg)
		if abs == "" {
			m.addNotice("拒绝附加工作区之外的文件: "+arg, true)
			return nil
		}
		if blocked, reason := agent.IsSensitivePath(abs); blocked {
			m.addNotice(reason, true)
			return nil
		}
		m.pendingAttachments = append(m.pendingAttachments, arg)
		m.addNotice("已附加到下条消息: "+arg, false)
		return nil
	case "/diff":
		overview := agent.GitDiffOverview(m.wsInfo.Root)
		snapCount := m.runner.SnapshotCount()
		if snapCount > 0 {
			overview += fmt.Sprintf("\n\n本会话可 /undo 回滚的写入操作: %d 次", snapCount)
		}
		m.addNotice(overview, false)
		return nil
	case "/undo":
		msg, err := m.runner.UndoLastEdit()
		if err != nil {
			m.addNotice(err.Error(), true)
			return nil
		}
		m.addNotice("✓ "+msg, false)
		return nil
	case "/compact", "/compress":
		if m.busy {
			m.addNotice("当前有任务正在执行，请稍后再试", true)
			return nil
		}
		if m.session == nil || len(m.session.Messages) < 4 {
			m.addNotice("当前会话较短（少于 4 条消息），无需压缩上下文", false)
			return nil
		}
		m.busy = true
		m.addNotice("正在压缩历史上下文...", false)
		return m.runCompactCmd()
	case "/model", "/m":
		if arg != "" {
			m.switchModel(arg)
			return nil
		}
		m.modal = modalModel
		m.modalFilter = ""
		m.modalIdx = 0
		for i, mod := range m.models {
			if mod.ID == m.session.Model {
				m.modalIdx = i
				break
			}
		}
		return fetchModelsCmd()
	case "/effort", "/reasoning":
		if arg != "" {
			parsed, ok := wb.ParseEffort(arg)
			if !ok {
				m.addNotice("思考等级只能是 minimal, low, medium, high, xhigh, max 或 off", true)
				return nil
			}
			eff, errMsg := wb.ResolveEffort(m.session.Model, parsed)
			if errMsg != "" {
				m.addNotice(errMsg, true)
				return nil
			}
			m.session.Effort = eff
			m.saveConfig()
			m.addNotice("思考深度已设为: "+eff, false)
			return nil
		}
		m.modal = modalEffort
		m.modalIdx = 0
		for i, c := range wb.EffortChoices(m.session.Model) {
			if c.Value == m.session.Effort {
				m.modalIdx = i
				break
			}
		}
		return nil
	case "/approval":
		if arg != "" {
			switch agent.ApprovalPolicy(strings.ToLower(arg)) {
			case agent.PolicyAsk, agent.PolicyAutoEdit, agent.PolicyFullAuto, agent.PolicyStrict:
				m.runner.SetPolicy(agent.ApprovalPolicy(strings.ToLower(arg)))
				m.saveConfig()
				m.addNotice("工具审批策略已设为: "+strings.ToLower(arg), false)
			default:
				m.addNotice("未知审批策略: "+arg+"（可选 ask / auto-edit / full-auto / strict）", true)
			}
			return nil
		}
		m.modal = modalApproval
		m.modalIdx = 0
		for i, o := range approvalOptions {
			if o.Policy == m.runner.Approval {
				m.modalIdx = i
				break
			}
		}
		return nil
	case "/mode":
		if arg != "" {
			l := strings.ToLower(arg)
			if l == "default" || l == "plan" {
				m.session.Mode = l
				m.saveConfig()
				m.addNotice("运行模式已设为: "+l, false)
			} else {
				m.addNotice("未知模式: "+arg+"（可选 default / plan）", true)
			}
			return nil
		}
		m.modal = modalMode
		m.modalIdx = 0
		if m.session.Mode == "plan" {
			m.modalIdx = 1
		}
		return nil
	case "/sessions", "/resume", "/r":
		if arg != "" {
			s, err := wb.LoadSession(arg)
			if err != nil {
				m.addNotice(err.Error(), true)
				return nil
			}
			if s == nil {
				m.addNotice("找不到会话: "+arg, true)
				return nil
			}
			m.session = s
			if len(m.roots) > 0 {
				m.session.Cwd = m.roots[0]
				m.session.Roots = m.roots
			}
			m.replaySession(s)
			m.addNotice(fmt.Sprintf("已恢复会话 %s (%d 条消息)", s.ID, len(s.Messages)), false)
			return nil
		}
		m.sessionsList = wb.ListSessions()
		m.modal = modalSessions
		m.modalIdx = 0
		return nil
	case "/login":
		if arg != "" {
			sess, err := wb.LoginWithAPIKey(arg)
			if err != nil {
				m.addNotice("登录失败: "+err.Error(), true)
				return nil
			}
			m.addNotice("✓ API Key 登录成功: "+sess.Account.UID, false)
			return fetchModelsCmd()
		}
		m.modal = modalLogin
		m.loginStage = loginMenu
		m.loginAuthURL = ""
		m.loginAPIKey = ""
		m.loginErr = ""
		m.modalIdx = 0
		return nil
	case "/logout":
		had, _ := wb.Logout(context.Background())
		if !had {
			m.addNotice("当前未登录 CLI 会话", false)
		} else {
			m.addNotice("已退出登录并清除本地 CLI 凭据", false)
		}
		return nil
	case "/status":
		info := wb.GetStatusInfo()
		who := "未登录"
		if info.CLILoggedIn {
			who = info.AuthSource
			if info.Account != nil {
				if info.Account.Nickname != "" {
					who = info.Account.Nickname + " (" + info.AuthSource + ")"
				} else if info.Account.UID != "" {
					who = info.Account.UID + " (" + info.AuthSource + ")"
				}
			}
		}
		ipc := "未运行"
		if info.DesktopWBIPCRunning {
			ipc = "运行中"
		}
		usageStr := "暂无"
		if m.session.Stats != nil && m.session.Stats.TotalTokens > 0 {
			usageStr = fmt.Sprintf("输入 %d · 输出 %d · 合计 %d tokens (%d 轮)",
				m.session.Stats.PromptTokens, m.session.Stats.CompletionTokens, m.session.Stats.TotalTokens, m.session.Stats.Turns)
		}
		extraSys := "无"
		if extra := agent.ExtraSystemPrompt(m.runner.CustomSystem); extra != "" {
			extraSys = fmt.Sprintf("已注入 (%d 字符)", len([]rune(extra)))
		}
		m.addNotice(fmt.Sprintf("账号: %s\n接口: %s\n凭据: %s\n配置: %s\n桌面端 WBIPC: %s\n模型来源: %s\n扩展系统提示: %s\n会话用量: %s",
			who, info.Endpoint, info.AuthFile, wb.ConfigFilePath(), ipc, m.modelsSource, extraSys, usageStr), false)
		return nil
	default:
		m.addNotice("未知命令: "+cmd+"（输入 /help 查看所有命令）", true)
		return nil
	}
}

func (m *Model) resizeComponents() {
	if m.width <= 0 || m.height <= 0 {
		return
	}
	compW := m.width - 4
	if compW < 20 {
		compW = 20
	}
	m.composer.SetWidth(compW)

	lines := m.composer.LineCount()
	if lines < 1 {
		lines = 1
	}
	if lines > 5 {
		lines = 5
	}
	m.composer.SetHeight(lines)

	reserved := lines + 5 // composer borders (2) + activity line (1) + footer (1) + spacing (1)
	if m.pendingPerm != nil {
		reserved += 8
	}
	if m.popupMode != "" {
		reserved += 7
	}
	vpH := m.height - reserved
	if vpH < 5 {
		vpH = 5
	}
	m.viewport.Width = m.width
	m.viewport.Height = vpH
}

func (m *Model) refreshViewport() {
	if !m.ready {
		return
	}
	content := m.renderTranscript()
	m.viewport.SetContent(content)
	if m.autoFollow {
		m.viewport.GotoBottom()
	}
}

func (m *Model) renderTranscript() string {
	w := m.width - 2
	if w < 24 {
		w = 24
	}
	var blocks []string
	blocks = append(blocks, m.renderBanner(w))

	for _, it := range m.items {
		switch it.Kind {
		case itemUser:
			wrapped := WrapText(it.Text, w-4)
			var uLines []string
			for idx, l := range strings.Split(wrapped, "\n") {
				prefix := m.theme.UserPrompt.Render("› ")
				if idx > 0 {
					prefix = "  "
				}
				uLines = append(uLines, prefix+m.theme.UserText.Render(l))
			}
			blocks = append(blocks, strings.Join(uLines, "\n"))

		case itemTool:
			blocks = append(blocks, m.renderToolItem(it, w))

		case itemAssistant:
			var parts []string
			if it.Reasoning != "" {
				if m.showThinking {
					rw := w - 4
					wrapped := WrapText(strings.TrimSpace(it.Reasoning), rw)
					var tLines []string
					tLines = append(tLines, m.theme.Warning.Render("• 思考过程 (Ctrl+T 折叠)"))
					for _, l := range strings.Split(wrapped, "\n") {
						tLines = append(tLines, m.theme.Dim.Render("  │ ")+m.theme.Thinking.Render(l))
					}
					parts = append(parts, strings.Join(tLines, "\n"))
				} else {
					linesCount := strings.Count(it.Reasoning, "\n") + 1
					parts = append(parts, m.theme.Dim.Render(fmt.Sprintf("• 思考过程已折叠 (%d 行，按 Ctrl+T 展开)", linesCount)))
				}
			}
			if it.Text != "" {
				parts = append(parts, RenderMarkdown(it.Text, w, m.theme))
			}
			if len(parts) > 0 {
				blocks = append(blocks, strings.Join(parts, "\n\n"))
			}

		case itemNotice:
			style := m.theme.Muted
			prefix := "• "
			if it.IsError {
				style = m.theme.Error
				prefix = "⚠ "
			}
			blocks = append(blocks, style.Render(WrapText(prefix+it.Text, w)))
		}
	}
	return strings.Join(blocks, "\n\n")
}

func (m *Model) renderBanner(w int) string {
	boxW := w
	if boxW > 92 {
		boxW = 92
	}
	innerW := boxW - 4

	info := wb.GetStatusInfo()
	authLabel := m.theme.Warning.Render("未登录 (/login)")
	if info.CLILoggedIn {
		who := info.AuthSource
		if info.Account != nil {
			if info.Account.Nickname != "" {
				who = info.Account.Nickname
			} else if info.Account.UID != "" {
				who = info.Account.UID
			}
		}
		authLabel = m.theme.Success.Render("✓ " + who)
	} else if info.DesktopWBIPCRunning {
		authLabel = m.theme.Success.Render("✓ 桌面端 WBIPC")
	}

	effortShow := ""
	if m.session.Effort != "" {
		effortShow = " (" + m.session.Effort + ")"
	}
	dirShow := m.wsInfo.Root
	if m.wsInfo.IsGitWorkspace {
		if m.wsInfo.Branch != "" {
			dirShow += " (git:" + m.wsInfo.Branch + ")"
		} else {
			dirShow += " (git)"
		}
	}

	lines := []string{
		m.theme.AccentBold.Render(">_ WorkBuddy TUI") + "  " + m.theme.Muted.Render("v"+wb.Version) + "  " + m.theme.Dim.Render("["+m.wsInfo.OS+"/"+m.wsInfo.Shell+"]"),
		"",
		WrapText(fmt.Sprintf("模型: %s%s    %s", m.session.Model, effortShow, m.theme.Dim.Render("/model · /effort")), innerW),
		WrapText(fmt.Sprintf("目录: %s", dirShow), innerW),
		WrapText(fmt.Sprintf("状态: %s    策略: %s (%s)    %s", authLabel, string(m.runner.Approval), m.session.Mode, m.theme.Dim.Render("/help")), innerW),
	}
	return m.theme.CardBorder.Width(boxW).Render(strings.Join(lines, "\n"))
}

func (m *Model) renderToolItem(it transcriptItem, w int) string {
	var icon string
	switch it.Status {
	case toolRunning:
		icon = m.spinner.View()
	case toolPending:
		icon = m.theme.Warning.Render("?")
	case toolDone:
		icon = m.theme.Success.Render("•")
	case toolFailed:
		icon = m.theme.Error.Render("✗")
	}
	head := fmt.Sprintf("%s %s", icon, lipgloss.NewStyle().Bold(true).Render(WrapText(it.Title, w-6)))
	if it.Preview != "" {
		head += "  " + m.theme.Muted.Render("("+it.Preview+")")
	}
	lines := []string{head}

	if it.Diff != nil && len(it.Diff.Lines) > 0 {
		limit := 8
		if m.verboseTools {
			limit = len(it.Diff.Lines)
		}
		for i, dl := range it.Diff.Lines {
			if i >= limit {
				lines = append(lines, m.theme.Dim.Render(fmt.Sprintf("  └ ... (+%d lines, Ctrl+O 展开)", len(it.Diff.Lines)-limit)))
				break
			}
			styled := m.theme.Muted.Render(dl)
			if strings.HasPrefix(dl, "+") {
				styled = m.theme.DiffAdd.Render(dl)
			} else if strings.HasPrefix(dl, "-") {
				styled = m.theme.DiffDel.Render(dl)
			}
			lines = append(lines, "  "+WrapText(styled, w-4))
		}
	} else if it.Output != "" && (m.verboseTools || it.Status == toolFailed) {
		outLines := strings.Split(strings.TrimSpace(it.Output), "\n")
		limit := 6
		if m.verboseTools {
			limit = 30
		}
		for i, ol := range outLines {
			if i >= limit {
				lines = append(lines, m.theme.Dim.Render(fmt.Sprintf("  └ ... (%d more lines)", len(outLines)-limit)))
				break
			}
			lines = append(lines, m.theme.Dim.Render("  │ ")+m.theme.Muted.Render(WrapText(ol, w-6)))
		}
	}
	return strings.Join(lines, "\n")
}

func (m Model) View() string {
	if !m.ready {
		return "正在初始化 WorkBuddy TUI..."
	}
	if m.modal != modalNone {
		modalView := m.renderModal(m.width, m.height)
		return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, modalView)
	}

	var sections []string
	sections = append(sections, m.viewport.View())

	if m.pendingPerm != nil {
		sections = append(sections, m.renderPermissionBar())
	} else if m.popupMode != "" {
		sections = append(sections, m.renderPopup())
	} else {
		sections = append(sections, m.renderActivityLine())
	}

	boxStyle := m.theme.BoxBorder
	if m.composer.Focused() && m.pendingPerm == nil {
		boxStyle = m.theme.FocusBox
	}
	sections = append(sections, boxStyle.Width(m.width-2).Render(m.composer.View()))
	sections = append(sections, m.renderFooter())

	return strings.Join(sections, "\n")
}

func (m *Model) renderActivityLine() string {
	if m.busy {
		elapsed := int(time.Since(m.turnStartedAt).Seconds())
		msg := fmt.Sprintf(" %s 正在处理 (第 %d 轮 · %ds) · Esc 取消", m.spinner.View(), m.turnRound, elapsed)
		if !m.autoFollow {
			msg += "   " + m.theme.Accent.Render("↓ 有新内容 (PgDn)")
		}
		return m.theme.Muted.Render(msg)
	}
	if m.statusToast != "" {
		return " " + m.theme.Warning.Render(m.statusToast)
	}
	if len(m.pendingAttachments) > 0 {
		return " " + m.theme.Accent.Render("📎 待发送附件: "+strings.Join(m.pendingAttachments, ", ")+" (/attach clear)")
	}
	if !m.autoFollow {
		return " " + m.theme.Accent.Render("↓ 已暂停自动滚动 (PgDn 回到底部)")
	}
	return ""
}

func (m *Model) renderPermissionBar() string {
	p := m.pendingPerm
	w := m.width - 4
	if w < 30 {
		w = 30
	}
	var lines []string
	lines = append(lines, m.theme.Warning.Bold(true).Render("需要工具执行权限确认"))
	lines = append(lines, WrapText("工具: "+p.Title, w))
	if p.ToolName == "bash" && p.Args.Command != "" {
		lines = append(lines, m.theme.CodeBlock.Render(WrapText("命令: "+p.Args.Command, w)))
	}
	if p.Diff != nil && len(p.Diff.Lines) > 0 {
		maxPreview := 4
		if len(p.Diff.Lines) < maxPreview {
			maxPreview = len(p.Diff.Lines)
		}
		for i := 0; i < maxPreview; i++ {
			dl := p.Diff.Lines[i]
			if strings.HasPrefix(dl, "+") {
				lines = append(lines, m.theme.DiffAdd.Render(WrapText(dl, w)))
			} else if strings.HasPrefix(dl, "-") {
				lines = append(lines, m.theme.DiffDel.Render(WrapText(dl, w)))
			} else {
				lines = append(lines, m.theme.Muted.Render(WrapText(dl, w)))
			}
		}
	}
	lines = append(lines, m.theme.AccentBold.Render("[y]")+" 允许本次   "+m.theme.Success.Bold(true).Render("[a]")+" 本会话始终允许 "+p.ToolName+"   "+m.theme.Error.Bold(true).Render("[n]")+" 拒绝")
	return m.theme.PermBox.Width(m.width - 2).Render(strings.Join(lines, "\n"))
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

func formatTokenCount(n int) string {
	if n >= 1000 {
		return fmt.Sprintf("%.1fk", float64(n)/1000.0)
	}
	return fmt.Sprintf("%d", n)
}

func (m *Model) renderFooter() string {
	effort := ""
	if m.session.Effort != "" {
		effort = "(" + m.session.Effort + ")"
	}
	mouseStr := "mouse:on"
	if !m.mouseEnabled {
		mouseStr = "mouse:off"
	}
	tokPart := ""
	if m.session.Stats != nil && m.session.Stats.TotalTokens > 0 {
		prefix := ""
		if m.lastUsage != nil && m.lastUsage.Estimated {
			prefix = "~"
		}
		tokPart = " · tok:" + prefix + formatTokenCount(m.session.Stats.TotalTokens)
		if m.session.Stats.LastContextTokens > 0 {
			for _, mod := range m.models {
				if mod.ID == m.session.Model && mod.MaxInputTokens > 0 {
					pct := (m.session.Stats.LastContextTokens * 100) / mod.MaxInputTokens
					tokPart += fmt.Sprintf(" (ctx %d%%)", pct)
					break
				}
			}
		}
	}
	left := fmt.Sprintf(" %s%s · %s · %s%s", m.session.Model, effort, m.session.Mode, string(m.runner.Approval), tokPart)
	right := fmt.Sprintf("%s · %s · Ctrl+M 鼠标 · /help ", m.wsInfo.Name, mouseStr)
	space := m.width - runewidth.StringWidth(left) - runewidth.StringWidth(right)
	if space < 1 {
		return m.theme.StatusBar.Render(truncateCols(left+" · "+right, m.width))
	}
	return m.theme.StatusBar.Render(left + strings.Repeat(" ", space) + right)
}

func truncateCols(s string, max int) string {
	if max <= 3 || runewidth.StringWidth(s) <= max {
		return s
	}
	var sb strings.Builder
	w := 0
	for _, r := range s {
		rw := runewidth.RuneWidth(r)
		if w+rw > max-1 {
			sb.WriteRune('…')
			break
		}
		sb.WriteRune(r)
		w += rw
	}
	return sb.String()
}
