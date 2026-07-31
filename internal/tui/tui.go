package tui

import (
	"context"
	"fmt"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/glamour/v2"
	"charm.land/glamour/v2/ansi"
	"charm.land/lipgloss/v2"

	"mewcode/internal/agent"
	"mewcode/internal/config"
	"mewcode/internal/conversation"
	"mewcode/internal/llm"
	"mewcode/internal/permission"
	"mewcode/internal/tool"
)

type sessionState int
type screenReadyMsg struct{}

const (
	stateSelecting sessionState = iota
	stateIdle
	stateStreaming
	stateConfirming
	stateCompacting
)

// Model 是 MewCode 的 Bubble Tea 状态。
type Model struct {
	state            sessionState
	textarea         textarea.Model
	viewport         viewport.Model
	spinner          spinner.Model
	list             list.Model
	renderer         *glamour.TermRenderer
	thinkingRenderer *glamour.TermRenderer
	providers        []config.ProviderConfig
	provider         llm.Provider
	agent            *agent.Agent
	mode             agent.RunMode
	registry         *tool.Registry
	executor         *tool.Executor
	permissions      *permission.Manager
	conv             *conversation.Conversation
	events           <-chan agent.Event
	approval         *agent.ApprovalRequest
	plan             *agent.PlanApproval
	curReply         string
	iteration        int
	thinking         bool
	turnStart        time.Time
	elapsed          time.Duration
	width            int
	height           int
	banner           string
	ctx              context.Context
	cancel           context.CancelFunc
	runCancel        context.CancelFunc
	startupErr       error
	darkBG           bool
	transcript       []transcriptEntry
	screenReady      bool
}

// New 创建 TUI model。
func New(
	providers []config.ProviderConfig,
	banner string,
	registry *tool.Registry,
	executor *tool.Executor,
	managers ...*permission.Manager,
) Model {
	ctx, cancel := context.WithCancel(context.Background())
	input := textarea.New()
	input.Prompt = "❯ "
	input.Placeholder = "Send a message..."
	input.ShowLineNumbers = false
	input.KeyMap.InsertNewline = key.NewBinding(key.WithKeys("alt+enter"))
	input.SetHeight(3)
	input.SetWidth(76)
	input.Focus()
	conversationViewport := viewport.New(
		viewport.WithWidth(80),
		viewport.WithHeight(17),
	)
	conversationViewport.SoftWrap = true
	conversationViewport.FillHeight = true

	var permissions *permission.Manager
	if len(managers) > 0 {
		permissions = managers[0]
	}
	m := Model{
		state:       stateIdle,
		mode:        agent.ModeAct,
		textarea:    input,
		viewport:    conversationViewport,
		spinner:     spinner.New(spinner.WithSpinner(spinner.Dot)),
		providers:   providers,
		registry:    registry,
		executor:    executor,
		permissions: permissions,
		conv:        &conversation.Conversation{},
		width:       80,
		height:      24,
		banner:      banner,
		ctx:         ctx,
		cancel:      cancel,
		transcript: []transcriptEntry{{
			kind: transcriptBanner,
			text: banner,
		}},
	}
	if len(providers) > 1 {
		m.state = stateSelecting
	} else if len(providers) == 1 {
		m.provider, m.startupErr = llm.New(providers[0])
		if m.startupErr == nil {
			m.agent, m.startupErr = agent.New(m.provider, registry, executor, permissions)
		}
	} else {
		m.startupErr = fmt.Errorf("providers 不能为空")
	}
	m.applyTerminalTheme(true)
	return m
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(
		m.textarea.Focus(),
		tea.RequestBackgroundColor,
		tea.Tick(50*time.Millisecond, func(time.Time) tea.Msg {
			return screenReadyMsg{}
		}),
	)
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case screenReadyMsg:
		m.screenReady = true
		m.refreshViewport(true)
	case tea.WindowSizeMsg:
		m.resize(msg.Width, msg.Height)
	case tea.BackgroundColorMsg:
		m.applyTerminalTheme(msg.IsDark())
	case tea.MouseWheelMsg:
		if m.state != stateSelecting {
			m.viewport, _ = m.viewport.Update(msg)
			return m, nil
		}
	case tea.KeyPressMsg:
		if msg.String() == "ctrl+c" {
			if m.state == stateCompacting {
				if m.runCancel != nil {
					m.runCancel()
				}
				return m, nil
			}
			if m.state == stateStreaming || m.state == stateConfirming {
				if m.runCancel != nil {
					m.runCancel()
				}
				wasConfirming := m.state == stateConfirming
				m.state = stateStreaming
				m.approval = nil
				m.plan = nil
				m.refreshViewport(m.viewport.AtBottom())
				if wasConfirming {
					return m, waitForEvent(m.events)
				}
				return m, nil
			}
			m.cancel()
			return m, tea.Quit
		}
		if m.state != stateSelecting {
			switch msg.String() {
			case "pgup":
				m.viewport.PageUp()
				return m, nil
			case "pgdown":
				m.viewport.PageDown()
				return m, nil
			case "home":
				m.viewport.GotoTop()
				return m, nil
			case "end":
				m.viewport.GotoBottom()
				return m, nil
			}
		}
	}

	switch m.state {
	case stateSelecting:
		return m.updateSelecting(msg)
	case stateIdle:
		return m.updateIdle(msg)
	case stateStreaming:
		return m.updateStreaming(msg)
	case stateConfirming:
		return m.updateConfirming(msg)
	case stateCompacting:
		return m.updateCompacting(msg)
	default:
		return m, nil
	}
}

func (m Model) View() tea.View {
	var content string
	if !m.screenReady {
		content = ""
	} else if m.state == stateSelecting {
		content = m.selectionView()
	} else {
		content = m.conversationView()
	}
	view := tea.NewView(content)
	view.AltScreen = true
	if m.state != stateSelecting {
		view.MouseMode = tea.MouseModeCellMotion
	}
	return view
}

// Run 启动全屏 TUI。
func (m Model) Run() error {
	if m.startupErr != nil {
		m.cancel()
		return m.startupErr
	}
	_, err := tea.NewProgram(m).Run()
	return err
}

func (m *Model) resize(width, height int) {
	m.width = max(width, 20)
	m.height = max(height, 8)
	m.textarea.SetWidth(max(m.width-6, 10))
	if m.state == stateSelecting {
		m.list.SetWidth(m.width)
		m.list.SetHeight(max(m.height-lipgloss.Height(m.banner)-1, 5))
	}
	m.rebuildRenderer()
	m.refreshViewport(m.viewport.AtBottom())
}

func (m *Model) rebuildRenderer() {
	renderer, err := newRenderer(
		newMarkdownStyle(m.darkBG),
		max(m.width-6, 20),
	)
	if err != nil {
		m.startupErr = fmt.Errorf("初始化 Markdown 渲染器失败: %w", err)
		return
	}
	thinkingRenderer, err := newRenderer(
		newThinkingMarkdownStyle(m.darkBG),
		max(m.width-6, 20),
	)
	if err != nil {
		m.startupErr = fmt.Errorf("初始化思考过程 Markdown 渲染器失败: %w", err)
		return
	}
	m.renderer = renderer
	m.thinkingRenderer = thinkingRenderer
}

func newRenderer(
	style ansi.StyleConfig,
	width int,
) (*glamour.TermRenderer, error) {
	return glamour.NewTermRenderer(
		glamour.WithStyles(style),
		glamour.WithWordWrap(width),
	)
}

func (m *Model) applyTerminalTheme(hasDarkBackground bool) {
	m.darkBG = hasDarkBackground
	m.textarea.SetStyles(textareaStyles(hasDarkBackground))
	m.spinner.Style = lipgloss.NewStyle().Foreground(
		lipgloss.LightDark(hasDarkBackground)(
			lipgloss.Color("#005faf"),
			lipgloss.Color("#89b4fa"),
		),
	)
	if m.state == stateSelecting {
		selected := m.list.GlobalIndex()
		m.list = newProviderList(
			m.providers,
			m.width,
			max(m.height-lipgloss.Height(m.banner)-1, 5),
			hasDarkBackground,
		)
		m.list.Select(selected)
	}
	m.rebuildRenderer()
	m.refreshViewport(m.viewport.AtBottom())
}
