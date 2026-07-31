package tui

import (
	"context"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"

	"mewcode/internal/agent"
	"mewcode/internal/llm"
	"mewcode/internal/permission"
)

type agentEventMsg agent.Event
type agentClosedMsg struct{}

type compactionDoneMsg struct {
	result agent.CompactionResult
	err    error
}

func waitForEvent(ch <-chan agent.Event) tea.Cmd {
	return func() tea.Msg {
		event, ok := <-ch
		if !ok {
			return agentClosedMsg{}
		}
		return agentEventMsg(event)
	}
}

func waitForCompaction(
	ctx context.Context,
	runner *agent.Agent,
	history []llm.Message,
) tea.Cmd {
	return func() tea.Msg {
		result, err := runner.Compact(ctx, history)
		return compactionDoneMsg{result: result, err: err}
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
	if text == "/compact" {
		if m.agent == nil {
			m.textarea.Reset()
			m.appendTranscript(transcriptEntry{
				kind: transcriptError,
				text: "agent 尚未初始化",
			})
			return m, nil
		}
		runCtx, runCancel := context.WithCancel(m.ctx)
		m.runCancel = runCancel
		m.turnStart = time.Now()
		m.elapsed = 0
		m.textarea.Reset()
		m.textarea.Blur()
		m.state = stateCompacting
		m.refreshViewport(true)
		return m, tea.Batch(
			waitForCompaction(runCtx, m.agent, m.conv.Messages()),
			m.spinner.Tick,
		)
	}
	if strings.HasPrefix(text, "/permissions") {
		fields := strings.Fields(text)
		if len(fields) != 2 || m.permissions == nil {
			m.textarea.Reset()
			m.appendTranscript(transcriptEntry{
				kind: transcriptError,
				text: "用法：/permissions strict|default|permissive",
			})
			return m, nil
		}
		if err := m.permissions.SetMode(permission.Mode(fields[1])); err != nil {
			m.textarea.Reset()
			m.appendTranscript(transcriptEntry{
				kind: transcriptError,
				text: err.Error(),
			})
			return m, nil
		}
		m.textarea.Reset()
		m.appendTranscript(transcriptEntry{
			kind: transcriptInfo,
			text: "Mode: " + modeLabel(m.mode) + " · Permission: " +
				strings.ToUpper(string(m.permissionMode())),
		})
		return m, nil
	}
	if text == "/plan" || text == "/act" {
		if text == "/plan" {
			m.mode = agent.ModePlanOnly
		} else {
			m.mode = agent.ModeAct
		}
		m.textarea.Reset()
		m.appendTranscript(transcriptEntry{
			kind: transcriptInfo,
			text: "Mode: " + modeLabel(m.mode) + " · Permission: " +
				strings.ToUpper(string(m.permissionMode())),
		})
		return m, nil
	}
	if m.agent == nil {
		m.textarea.Reset()
		m.appendTranscript(transcriptEntry{
			kind: transcriptError,
			text: "agent 尚未初始化",
		})
		return m, nil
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
	m.transcript = append(m.transcript, transcriptEntry{
		kind: transcriptUser,
		text: text,
	})
	m.refreshViewport(true)

	return m, tea.Batch(
		waitForEvent(m.events),
		m.spinner.Tick,
	)
}

func (m Model) updateStreaming(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case agentEventMsg:
		event := agent.Event(msg)
		follow := m.viewport.AtBottom()
		switch event.Kind {
		case agent.EventError:
			if event.Turn != nil {
				m.applyTurn(event.Turn)
			}
			message := "未知错误"
			if event.Err != nil {
				message = event.Err.Error()
			}
			m.transcript = append(m.transcript, transcriptEntry{
				kind: transcriptError,
				text: message,
			})
			m.finishTurn()
			m.refreshViewport(follow)
			return m, m.textarea.Focus()
		case agent.EventCancelled:
			if event.Turn != nil {
				m.applyTurn(event.Turn)
			}
			cancelled := ""
			if event.Err != nil {
				cancelled = event.Err.Error()
			}
			m.transcript = append(m.transcript, transcriptEntry{
				kind: transcriptCancelled,
				text: cancelled,
			})
			m.finishTurn()
			m.refreshViewport(follow)
			return m, m.textarea.Focus()
		case agent.EventFinalReply:
			m.elapsed = time.Since(m.turnStart)
			usage := llm.Usage{}
			if event.Turn != nil {
				m.applyTurn(event.Turn)
				usage = event.Turn.Usage
			}
			reply := event.Text
			if event.Turn != nil {
				reply = event.Turn.Reply
			}
			m.transcript = append(m.transcript, transcriptEntry{
				kind:    transcriptAssistant,
				text:    reply,
				elapsed: m.elapsed,
				usage:   usage,
			})
			m.finishTurn()
			m.refreshViewport(follow)
			return m, m.textarea.Focus()
		case agent.EventUserMessage:
			return m, waitForEvent(m.events)
		case agent.EventThinkingDelta:
			m.thinking = true
			m.layoutViewport()
			return m, waitForEvent(m.events)
		case agent.EventModelTextDelta:
			if m.iteration != event.Iteration {
				if strings.TrimSpace(m.curReply) != "" {
					m.transcript = append(m.transcript, transcriptEntry{
						kind: transcriptThinking,
						text: m.curReply,
					})
				}
				m.iteration = event.Iteration
				m.curReply = ""
			}
			m.thinking = false
			m.curReply += event.Text
			m.refreshViewport(follow)
			return m, waitForEvent(m.events)
		case agent.EventApprovalRequired:
			m.approval = event.Approval
			m.state = stateConfirming
			m.refreshViewport(follow)
			return m, nil
		case agent.EventPlanReady:
			m.plan = event.Plan
			m.transcript = append(m.transcript, transcriptEntry{
				kind: transcriptPlan,
				text: event.Text,
			})
			m.curReply = ""
			m.state = stateConfirming
			m.refreshViewport(follow)
			return m, nil
		case agent.EventCacheUsage:
			if event.Usage == nil ||
				(event.Usage.CacheReadInputTokens == 0 &&
					event.Usage.CacheCreationInputTokens == 0) {
				return m, waitForEvent(m.events)
			}
			m.transcript = append(m.transcript, transcriptEntry{
				kind:  transcriptCache,
				usage: *event.Usage,
			})
			m.refreshViewport(follow)
			return m, waitForEvent(m.events)
		case agent.EventCompaction:
			if event.Compaction != nil {
				m.transcript = append(m.transcript, transcriptEntry{
					kind:  transcriptCompaction,
					stats: *event.Compaction,
				})
			} else {
				m.transcript = append(m.transcript, transcriptEntry{
					kind: transcriptInfo,
					text: event.Text,
				})
			}
			m.refreshViewport(follow)
			return m, waitForEvent(m.events)
		case agent.EventToolCallStarted, agent.EventToolResult:
			if strings.TrimSpace(m.curReply) != "" {
				m.transcript = append(m.transcript, transcriptEntry{
					kind: transcriptThinking,
					text: m.curReply,
				})
				m.curReply = ""
			}
			m.transcript = append(m.transcript, transcriptEntry{
				kind:  transcriptTool,
				event: event,
			})
			m.refreshViewport(follow)
			return m, waitForEvent(m.events)
		default:
			return m, waitForEvent(m.events)
		}
	case agentClosedMsg:
		follow := m.viewport.AtBottom()
		m.transcript = append(m.transcript, transcriptEntry{
			kind: transcriptError,
			text: "agent 事件流意外结束",
		})
		m.finishTurn()
		m.refreshViewport(follow)
		return m, m.textarea.Focus()
	case spinner.TickMsg:
		m.elapsed = time.Since(m.turnStart)
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m Model) updateCompacting(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case compactionDoneMsg:
		follow := m.viewport.AtBottom()
		if msg.err != nil {
			m.transcript = append(m.transcript, transcriptEntry{
				kind: transcriptError,
				text: msg.err.Error(),
			})
			m.finishTurn()
			m.refreshViewport(follow)
			return m, m.textarea.Focus()
		}
		m.conv.Replace(msg.result.Messages)
		m.transcript = append(m.transcript, transcriptEntry{
			kind:       transcriptCompaction,
			compaction: msg.result,
		})
		m.finishTurn()
		m.refreshViewport(follow)
		return m, m.textarea.Focus()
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
	m.refreshViewport(m.viewport.AtBottom())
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

func (m *Model) applyTurn(turn *agent.TurnResult) {
	if turn.HistoryChanged {
		m.conv.Replace(turn.History)
	}
	m.conv.Append(turn.Trace...)
}
