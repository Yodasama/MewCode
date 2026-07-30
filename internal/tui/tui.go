package tui

import (
	"context"
	"fmt"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/glamour/v2"

	"mewcode/internal/agent"
	"mewcode/internal/config"
	"mewcode/internal/conversation"
	"mewcode/internal/llm"
	"mewcode/internal/permission"
	"mewcode/internal/tool"
)

type sessionState int

const (
	stateSelecting sessionState = iota
	stateIdle
	stateStreaming
	stateConfirming
	stateCompacting
)

// Model 是 MewCode 的 Bubble Tea 状态。
type Model struct {
	state       sessionState
	textarea    textarea.Model
	spinner     spinner.Model
	list        list.Model
	renderer    *glamour.TermRenderer
	providers   []config.ProviderConfig
	provider    llm.Provider
	agent       *agent.Agent
	mode        agent.RunMode
	registry    *tool.Registry
	executor    *tool.Executor
	permissions *permission.Manager
	conv        *conversation.Conversation
	events      <-chan agent.Event
	approval    *agent.ApprovalRequest
	plan        *agent.PlanApproval
	curReply    string
	iteration   int
	thinking    bool
	turnStart   time.Time
	elapsed     time.Duration
	width       int
	height      int
	banner      string
	ctx         context.Context
	cancel      context.CancelFunc
	runCancel   context.CancelFunc
	startupErr  error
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

	var permissions *permission.Manager
	if len(managers) > 0 {
		permissions = managers[0]
	}
	m := Model{
		state:       stateIdle,
		mode:        agent.ModeAct,
		textarea:    input,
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
	}
	m.rebuildRenderer()

	if len(providers) > 1 {
		m.state = stateSelecting
		m.list = newProviderList(providers, m.width, m.height)
	} else if len(providers) == 1 {
		m.provider, m.startupErr = llm.New(providers[0])
		if m.startupErr == nil {
			m.agent, m.startupErr = agent.New(m.provider, registry, executor, permissions)
		}
	} else {
		m.startupErr = fmt.Errorf("providers 不能为空")
	}
	return m
}

func (m Model) Init() tea.Cmd {
	if m.state == stateSelecting {
		return tea.Println(m.banner)
	}
	return tea.Batch(tea.Println(m.banner), m.textarea.Focus())
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.resize(msg.Width, msg.Height)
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
				if wasConfirming {
					return m, waitForEvent(m.events)
				}
				return m, nil
			}
			m.cancel()
			return m, tea.Quit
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
	if m.state == stateSelecting {
		content = m.list.View()
	} else {
		content = m.conversationView()
	}
	view := tea.NewView(content)
	view.AltScreen = false
	return view
}

// Run 启动 inline TUI。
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
		m.list.SetHeight(max(m.height-2, 5))
	}
	m.rebuildRenderer()
}

func (m *Model) rebuildRenderer() {
	renderer, err := glamour.NewTermRenderer(
		glamour.WithStandardStyle("dark"),
		glamour.WithWordWrap(max(m.width-6, 20)),
	)
	if err != nil {
		m.startupErr = fmt.Errorf("初始化 Markdown 渲染器失败: %w", err)
		return
	}
	m.renderer = renderer
}
