package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"

	"mewcode/internal/agent"
	"mewcode/internal/permission"
)

type agentEventMsg agent.Event
type agentClosedMsg struct{}

func waitForEvent(ch <-chan agent.Event) tea.Cmd {
	return func() tea.Msg {
		event, ok := <-ch
		if !ok {
			return agentClosedMsg{}
		}
		return agentEventMsg(event)
	}
}

func (m Model) updateIdle(msg tea.Msg) (tea.Model, tea.Cmd) {
	if keyMsg, ok := msg.(tea.KeyPressMsg); ok && keyMsg.String() == "enter" {
		return m.submit()
	}

	var cmd tea.Cmd
	m.textarea, cmd = m.textarea.Update(msg)
	return m, cmd
}

func (m Model) submit() (tea.Model, tea.Cmd) {
	text := strings.TrimSpace(m.textarea.Value())
	if text == "" {
		return m, nil
	}
	if text == "/exit" {
		m.cancel()
		return m, tea.Quit
	}
	if strings.HasPrefix(text, "/permissions") {
		fields := strings.Fields(text)
		if len(fields) != 2 || m.permissions == nil {
			m.textarea.Reset()
			return m, tea.Println(errorBlock(
				fmt.Errorf("用法：/permissions strict|default|permissive"), m.width,
			))
		}
		if err := m.permissions.SetMode(permission.Mode(fields[1])); err != nil {
			m.textarea.Reset()
			return m, tea.Println(errorBlock(err, m.width))
		}
		m.textarea.Reset()
		return m, tea.Println(modeBlock(m.mode, m.permissionMode(), m.width))
	}
	if text == "/plan" || text == "/act" {
		if text == "/plan" {
			m.mode = agent.ModePlanOnly
		} else {
			m.mode = agent.ModeAct
		}
		m.textarea.Reset()
		return m, tea.Println(modeBlock(m.mode, m.permissionMode(), m.width))
	}
	if m.agent == nil {
		return m, tea.Println(errorBlock(fmt.Errorf("agent 尚未初始化"), m.width))
	}

	m.curReply = ""
	m.iteration = 0
	m.thinking = false
	m.elapsed = 0
	m.turnStart = time.Now()
	runCtx, runCancel := context.WithCancel(m.ctx)
	m.runCancel = runCancel
	m.events = m.agent.RunWithOptions(
		runCtx,
		m.conv.Messages(),
		text,
		agent.RunOptions{Mode: m.mode},
	)
	m.textarea.Reset()
	m.textarea.Blur()
	m.state = stateStreaming

	return m, tea.Batch(
		tea.Println(userBlock(text, m.width)),
		waitForEvent(m.events),
		m.spinner.Tick,
	)
}

func (m Model) updateStreaming(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case agentEventMsg:
		event := agent.Event(msg)
		switch event.Kind {
		case agent.EventError:
			if event.Turn != nil {
				m.conv.Append(event.Turn.Trace...)
			}
			m.finishTurn()
			return m, tea.Batch(
				tea.Println(errorBlock(event.Err, m.width)),
				m.textarea.Focus(),
			)
		case agent.EventCancelled:
			if event.Turn != nil {
				m.conv.Append(event.Turn.Trace...)
			}
			m.finishTurn()
			return m, tea.Batch(
				tea.Println(cancelledBlock(event.Err, m.width)),
				m.textarea.Focus(),
			)
		case agent.EventFinalReply:
			m.elapsed = time.Since(m.turnStart)
			if event.Turn != nil {
				m.conv.Append(event.Turn.Trace...)
			}
			reply := event.Text
			if event.Turn != nil {
				reply = event.Turn.Reply
			}
			m.finishTurn()
			return m, tea.Batch(
				tea.Println(m.renderAssistant(reply, m.elapsed)),
				m.textarea.Focus(),
			)
		case agent.EventUserMessage:
			return m, waitForEvent(m.events)
		case agent.EventThinkingDelta:
			m.thinking = true
			return m, waitForEvent(m.events)
		case agent.EventModelTextDelta:
			if m.iteration != event.Iteration {
				m.iteration = event.Iteration
				m.curReply = ""
			}
			m.thinking = false
			m.curReply += event.Text
			return m, waitForEvent(m.events)
		case agent.EventApprovalRequired:
			m.approval = event.Approval
			m.state = stateConfirming
			return m, nil
		case agent.EventPlanReady:
			m.plan = event.Plan
			m.curReply = ""
			m.state = stateConfirming
			return m, tea.Println(intermediateBlock(event.Text, m.width))
		case agent.EventCacheUsage:
			if event.Usage == nil ||
				(event.Usage.CacheReadInputTokens == 0 &&
					event.Usage.CacheCreationInputTokens == 0) {
				return m, waitForEvent(m.events)
			}
			return m, tea.Batch(
				tea.Println(cacheUsageBlock(*event.Usage, m.width)),
				waitForEvent(m.events),
			)
		case agent.EventToolCallStarted, agent.EventToolResult:
			commands := make([]tea.Cmd, 0, 3)
			if m.curReply != "" {
				commands = append(commands, tea.Println(intermediateBlock(m.curReply, m.width)))
				m.curReply = ""
			}
			commands = append(
				commands,
				tea.Println(toolEventBlock(event, m.width)),
				waitForEvent(m.events),
			)
			return m, tea.Batch(commands...)
		default:
			return m, waitForEvent(m.events)
		}
	case agentClosedMsg:
		m.finishTurn()
		return m, tea.Batch(
			tea.Println(errorBlock(fmt.Errorf("agent 事件流意外结束"), m.width)),
			m.textarea.Focus(),
		)
	case spinner.TickMsg:
		m.elapsed = time.Since(m.turnStart)
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m Model) updateConfirming(msg tea.Msg) (tea.Model, tea.Cmd) {
	keyMsg, ok := msg.(tea.KeyPressMsg)
	if !ok || (m.approval == nil && m.plan == nil) {
		return m, nil
	}
	key := strings.ToLower(keyMsg.String())
	if m.plan != nil {
		if key != "y" && key != "n" && key != "esc" && key != "enter" {
			return m, nil
		}
		approved := key == "y"
		m.plan.Reply <- approved
		m.plan = nil
		if approved {
			m.mode = agent.ModeAct
		}
	} else {
		choice := permission.ApprovalDeny
		switch key {
		case "y":
			choice = permission.ApprovalOnce
		case "s":
			choice = permission.ApprovalSession
		case "p":
			choice = permission.ApprovalProject
		case "g":
			choice = permission.ApprovalGlobal
		case "n", "esc", "enter":
		default:
			return m, nil
		}
		m.approval.Reply <- choice
		m.approval = nil
	}
	m.state = stateStreaming
	return m, waitForEvent(m.events)
}

func (m *Model) finishTurn() {
	m.state = stateIdle
	m.events = nil
	m.approval = nil
	m.plan = nil
	m.curReply = ""
	m.iteration = 0
	m.thinking = false
	if m.runCancel != nil {
		m.runCancel()
		m.runCancel = nil
	}
}
