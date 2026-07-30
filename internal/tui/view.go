package tui

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"mewcode/internal/agent"
	"mewcode/internal/llm"
	"mewcode/internal/permission"
)

var (
	inputStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("240")).
			Padding(0, 1)
	statusStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("241"))
	errorStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("9"))
)

func (m Model) conversationView() string {
	var sections []string
	if m.state == stateStreaming || m.state == stateConfirming || m.state == stateCompacting {
		reply := m.curReply
		if reply != "" {
			sections = append(sections, "● "+reply)
		}
		if m.state == stateCompacting {
			sections = append(sections, fmt.Sprintf(
				"%s Compacting… (%s)", m.spinner.View(), formatDuration(m.elapsed),
			))
		} else if m.state == stateConfirming && m.approval != nil {
			sections = append(sections, approvalBlock(m.approval, m.width))
		} else if m.state == stateConfirming && m.plan != nil {
			sections = append(sections, planApprovalBlock(m.width))
		} else {
			label := "Imagining…"
			if m.thinking {
				label = "Thinking…"
			}
			sections = append(sections, fmt.Sprintf(
				"%s %s (%s)", m.spinner.View(), label, formatDuration(m.elapsed),
			))
		}
	}

	input := inputStyle.Width(max(m.width-2, 18)).Render(m.textarea.View())
	sections = append(sections, input, m.statusBar())
	return strings.Join(sections, "\n")
}

func (m Model) statusBar() string {
	if m.provider == nil {
		return ""
	}
	left := m.provider.Name()
	if m.mode == agent.ModePlanOnly {
		left += "  PLAN"
	}
	left += "  " + strings.ToUpper(string(m.permissionMode()))
	right := m.provider.Model()
	gap := max(m.width-lipgloss.Width(left)-lipgloss.Width(right), 1)
	return statusStyle.Render(left + strings.Repeat(" ", gap) + right)
}

func userBlock(text string, width int) string {
	return lipgloss.NewStyle().Width(max(width-2, 18)).Render("● " + text)
}

func errorBlock(err error, width int) string {
	message := fmt.Sprintf("● Error: %v", err)
	return errorStyle.Width(max(width-2, 18)).Render(message)
}

func toolEventBlock(event agent.Event, width int) string {
	name := ""
	if event.Call != nil {
		name = event.Call.Name
	}
	var status string
	switch event.Kind {
	case agent.EventToolCallStarted:
		if name == "search_tools" {
			status = "搜索工具"
		} else {
			status = "正在执行"
		}
	case agent.EventToolResult:
		status = "执行成功"
		if event.ToolResult != nil && event.ToolResult.IsError {
			status = "执行失败"
			if strings.Contains(event.ToolResult.Output, "用户拒绝") {
				status = "用户拒绝"
			} else if strings.Contains(event.ToolResult.Output, "plan-only") {
				status = "计划模式拦截"
			}
		}
	default:
		status = string(event.Kind)
	}
	detail := event.Text
	if event.Kind == agent.EventToolCallStarted {
		detail = truncateText(detail, 2048)
	} else {
		detail = truncateText(detail, 500)
	}
	message := fmt.Sprintf("● %s: %s", status, name)
	if detail != "" {
		message += "\n  " + detail
	}
	return statusStyle.Width(max(width-2, 18)).Render(message)
}

func intermediateBlock(text string, width int) string {
	return statusStyle.Width(max(width-2, 18)).Render("● " + text)
}

func cacheUsageBlock(usage llm.Usage, width int) string {
	message := fmt.Sprintf(
		"● Prompt cache: read %d, write %d tokens",
		usage.CacheReadInputTokens,
		usage.CacheCreationInputTokens,
	)
	return statusStyle.Width(max(width-2, 18)).Render(message)
}

func compactionBlock(result agent.CompactionResult, width int) string {
	message := fmt.Sprintf(
		"● Context compacted: %d → %d messages",
		result.Before,
		result.After,
	)
	if result.Spilled.Files > 0 {
		message += fmt.Sprintf(
			" · stored %d tool results (%d bytes)",
			result.Spilled.Files,
			result.Spilled.Bytes,
		)
	}
	return statusStyle.Width(max(width-2, 18)).Render(message)
}

func modeBlock(mode agent.RunMode, permissionMode permission.Mode, width int) string {
	label := "ACT"
	if mode == agent.ModePlanOnly {
		label = "PLAN"
	}
	return statusStyle.Width(max(width-2, 18)).Render(
		"● Mode: " + label + " · Permission: " +
			strings.ToUpper(string(permissionMode)),
	)
}

func cancelledBlock(err error, width int) string {
	message := "● Cancelled"
	if err != nil {
		message += ": " + err.Error()
	}
	return statusStyle.Width(max(width-2, 18)).Render(message)
}

func approvalBlock(approval *agent.ApprovalRequest, width int) string {
	message := fmt.Sprintf(
		"允许执行 %s？\n%s\n原因：%s（%s）\n"+
			"[y] 本次 / [s] 会话 / [p] 项目 / [g] 全局 / [N] 拒绝",
		approval.Call.Name,
		truncateText(approval.Summary, 2048),
		approval.Decision.Reason,
		approval.Decision.Scope,
	)
	return inputStyle.Width(max(width-2, 18)).Render(message)
}

func (m Model) permissionMode() permission.Mode {
	if m.permissions == nil {
		return permission.ModeDefault
	}
	return m.permissions.Mode()
}

func planApprovalBlock(width int) string {
	return inputStyle.Width(max(width-2, 18)).Render(
		"计划已生成，是否自动进入 ACT 并执行？\n[y/N]",
	)
}

func truncateText(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	const marker = "…"
	end := limit - len(marker)
	if end < 0 {
		end = 0
	}
	for end > 0 && value[end]&0xC0 == 0x80 {
		end--
	}
	return value[:end] + marker
}

func (m Model) renderAssistant(reply string, elapsed time.Duration) string {
	rendered := reply
	if m.renderer != nil {
		if value, err := m.renderer.Render(reply); err == nil {
			rendered = strings.TrimSpace(value)
		}
	}
	return fmt.Sprintf("● %s\n%s", rendered, statusStyle.Render("Responded in "+formatDuration(elapsed)))
}

func formatDuration(duration time.Duration) string {
	if duration < time.Second {
		return fmt.Sprintf("%.1fs", duration.Seconds())
	}
	return fmt.Sprintf("%.0fs", duration.Seconds())
}
