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
	itemShell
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

type shellFinishedMsg struct {
	seq     int
	command string
	output  string
	err     error
}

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

	queuedMessages    []queuedMessage // user messages queued while busy
	queueFlushPending bool            // fire queued messages once current turn ends

	shellMode  bool        // '!' shell mode: composer input runs as a shell command
	shellSeq   int         // monotonic id for shell commands
	shellItems map[int]int // shellSeq -> index in m.items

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

	modal        modalKind
	modalIdx     int
	modalFilter  string
	sessionsList []*wb.Session
	loginStage   loginStage
	loginAuthURL string
	loginAPIKey  string
	loginErr     string
	loginCancel  context.CancelFunc

	statusToast string

	// renderDirty marks transcript changes that arrived as streaming deltas.
	// They are painted on the next spinner tick instead of on every token.
	renderDirty bool

	// tcache memoises rendered transcript blocks; renderEpoch is bumped by
	// anything that mutates an item older than the tail.
	tcache      transcriptCache
	renderEpoch int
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
		shellItems:   map[int]int{},
	}
	if len(sess.Messages) > 0 {
		m.replaySession(sess)
	}
	m.syncModelWindow()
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
			m.renderDirty = false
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
			m.syncModelWindow()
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

	case shellFinishedMsg:
		m.handleShellFinished(msg)

	case agentEventMsg:
		m.handleAgentEvent(msg.ev)
		// A turn just ended (done/cancelled/error). If an Enter-insert was
		// requested while busy, launch the queued turn now. Flush FIRST: when a
		// new turn starts it replaces m.turnEvents, so re-registering the old
		// channel afterwards would deliver agentClosedMsg and clobber it.
		if cmd := m.maybeFlushQueued(); cmd != nil {
			cmds = append(cmds, cmd)
		} else if m.turnEvents != nil {
			cmds = append(cmds, waitForAgentEvent(m.turnEvents))
		}

	case agentClosedMsg:
		m.busy = false
		m.pendingPerm = nil
		m.sealRunningTools(toolFailed, "已中断")
		m.turnEvents = nil
		m.turnCancel = nil
		m.resizeComponents()
		m.refreshViewport()

	case compactFinishedMsg:
		m.busy = false
		m.pendingPerm = nil
		m.sealRunningTools(toolFailed, "已压缩上下文")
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
		// Compaction also ends a "busy" period; without flushing, messages queued
		// during it sat until some unrelated later turn finished.
		if cmd := m.maybeFlushQueued(); cmd != nil {
			cmds = append(cmds, cmd)
		}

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

// syncModelWindow feeds the active model's context window into the agent so
// compaction thresholds scale with it (0.3 of the window before a turn, 0.7
// during one) instead of a fixed 40k that was sized for a 24k request budget.
func (m *Model) syncModelWindow() {
	if m.session == nil {
		return
	}
	for _, mod := range m.models {
		if mod.ID != m.session.Model {
			continue
		}
		if mod.MaxInputTokens > 0 {
			agent.ModelWindowTokens = mod.MaxInputTokens
			return
		}
	}
	// Remote model list not loaded yet (or the model is unknown): use the static
	// table so compaction thresholds are still scaled to the real window.
	if w := wb.StaticModelWindow(m.session.Model); w > 0 {
		agent.ModelWindowTokens = w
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
