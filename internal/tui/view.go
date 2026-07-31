package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/textarea"
	"charm.land/glamour/v2"
	"charm.land/glamour/v2/ansi"
	glamourstyles "charm.land/glamour/v2/styles"
	"charm.land/lipgloss/v2"

	"mewcode/internal/agent"
	"mewcode/internal/llm"
	"mewcode/internal/permission"
)

var (
	inputStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			Padding(0, 1)
	statusStyle = lipgloss.NewStyle()
	errorStyle  = lipgloss.NewStyle().Bold(true)
)

func textareaStyles(hasDarkBackground bool) textarea.Styles {
	styles := textarea.DefaultStyles(hasDarkBackground)
	text := lipgloss.NewStyle()
	placeholder := lipgloss.NewStyle().Italic(true)

	styles.Focused.CursorLine = lipgloss.NewStyle()
	styles.Focused.EndOfBuffer = lipgloss.NewStyle()
	styles.Focused.Placeholder = placeholder
	styles.Focused.Prompt = lipgloss.NewStyle().Bold(true)
	styles.Focused.Text = text

	styles.Blurred.CursorLine = lipgloss.NewStyle()
	styles.Blurred.EndOfBuffer = lipgloss.NewStyle()
	styles.Blurred.Placeholder = placeholder
	styles.Blurred.Prompt = text
	styles.Blurred.Text = text
	styles.Cursor.Color = lipgloss.LightDark(hasDarkBackground)(
		lipgloss.Color("#005faf"),
		lipgloss.Color("#89b4fa"),
	)
	return styles
}

type markdownPalette struct {
	foreground  string
	muted       string
	accent      string
	error       string
	keyword     string
	operator    string
	punctuation string
	attribute   string
	class       string
	stringValue string
	escape      string
}

func newMarkdownStyle(hasDarkBackground bool) ansi.StyleConfig {
	style := glamourstyles.LightStyleConfig
	palette := markdownPalette{
		foreground:  "#1f2328",
		muted:       "#4b5563",
		accent:      "#005faf",
		error:       "#b42318",
		keyword:     "#7e22ce",
		operator:    "#0369a1",
		punctuation: "#374151",
		attribute:   "#9a3412",
		class:       "#854d0e",
		stringValue: "#166534",
		escape:      "#0f766e",
	}
	if hasDarkBackground {
		style = glamourstyles.DarkStyleConfig
		palette = markdownPalette{
			foreground:  "#f5f5f5",
			muted:       "#cdd6f4",
			accent:      "#89b4fa",
			error:       "#ff7b86",
			keyword:     "#cba6f7",
			operator:    "#89dceb",
			punctuation: "#bac2de",
			attribute:   "#fab387",
			class:       "#f9e2af",
			stringValue: "#a6e3a1",
			escape:      "#94e2d5",
		}
	}

	// 正文跟随终端默认前景色，避免依赖 Ghostty 的 ANSI 灰色调色板。
	style.Document.Color = nil
	style.Heading.Color = stringPointer(palette.accent)
	style.H1.Color = stringPointer(palette.accent)
	style.H1.BackgroundColor = nil
	style.H6.Color = stringPointer(palette.accent)
	style.HorizontalRule.Color = stringPointer(palette.muted)
	style.Link.Color = stringPointer(palette.accent)
	style.LinkText.Color = stringPointer(palette.accent)
	style.Image.Color = stringPointer(palette.accent)
	style.ImageText.Color = stringPointer(palette.muted)
	style.Code.Color = stringPointer(palette.attribute)
	style.Code.BackgroundColor = nil
	style.CodeBlock.Color = stringPointer(palette.foreground)
	style.CodeBlock.BackgroundColor = nil

	chroma := *style.CodeBlock.Chroma
	chroma.Text.Color = stringPointer(palette.foreground)
	chroma.Error.Color = stringPointer(palette.error)
	chroma.Error.BackgroundColor = nil
	chroma.Comment.Color = stringPointer(palette.muted)
	chroma.CommentPreproc.Color = stringPointer(palette.attribute)
	chroma.Keyword.Color = stringPointer(palette.keyword)
	chroma.KeywordReserved.Color = stringPointer(palette.keyword)
	chroma.KeywordNamespace.Color = stringPointer(palette.keyword)
	chroma.KeywordType.Color = stringPointer(palette.accent)
	chroma.Operator.Color = stringPointer(palette.operator)
	chroma.Punctuation.Color = stringPointer(palette.punctuation)
	chroma.Name.Color = stringPointer(palette.foreground)
	chroma.NameAttribute.Color = stringPointer(palette.attribute)
	chroma.NameClass.Color = stringPointer(palette.class)
	chroma.NameFunction.Color = stringPointer(palette.accent)
	chroma.LiteralNumber.Color = stringPointer(palette.attribute)
	chroma.LiteralString.Color = stringPointer(palette.stringValue)
	chroma.LiteralStringEscape.Color = stringPointer(palette.escape)
	chroma.GenericDeleted.Color = stringPointer(palette.error)
	chroma.GenericInserted.Color = stringPointer(palette.stringValue)
	chroma.GenericSubheading.Color = stringPointer(palette.punctuation)
	chroma.Background = ansi.StylePrimitive{}
	style.CodeBlock.Chroma = &chroma
	return style
}

func newThinkingMarkdownStyle(hasDarkBackground bool) ansi.StyleConfig {
	style := newMarkdownStyle(hasDarkBackground)
	foreground := "#5c6370"
	accent := "#475569"
	if hasDarkBackground {
		foreground = "#a6adc8"
		accent = "#bac2de"
	}
	style.Document.Color = stringPointer(foreground)
	style.Heading.Color = stringPointer(accent)
	style.H1.Color = stringPointer(accent)
	style.H6.Color = stringPointer(accent)
	return style
}

func stringPointer(value string) *string {
	return &value
}

func (m Model) selectionView() string {
	return strings.TrimRight(m.banner, "\n") + "\n" + m.list.View()
}

func (m Model) activityView() string {
	var sections []string
	if m.state == stateStreaming || m.state == stateConfirming || m.state == stateCompacting {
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
	return strings.Join(sections, "\n")
}

func (m Model) footerView() string {
	var sections []string
	if activity := m.activityView(); activity != "" {
		sections = append(sections, activity)
	}
	input := inputStyle.Width(max(m.width-2, 18)).Render(m.textarea.View())
	sections = append(sections, input, m.statusBar())
	return strings.Join(sections, "\n")
}

func (m *Model) layoutViewport() {
	footerHeight := lipgloss.Height(m.footerView())
	m.viewport.SetWidth(m.width)
	m.viewport.SetHeight(max(m.height-footerHeight, 1))
}

func (m Model) conversationView() string {
	return m.viewport.View() + "\n" + m.footerView()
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

func assistantTextBlock(text string, width int) string {
	separator := horizontalSeparator(width)
	return separator + "\n" + strings.Trim(text, "\n") + "\n" + separator
}

func horizontalSeparator(width int) string {
	return strings.Repeat("─", max(width-2, 18))
}

func cacheUsageBlock(usage llm.Usage, width int) string {
	message := fmt.Sprintf(
		"● Prompt cache: read %d, write %d tokens",
		usage.CacheReadInputTokens,
		usage.CacheCreationInputTokens,
	)
	return statusStyle.Width(max(width-2, 18)).Render(message)
}

func compactionBlock(
	result agent.CompactionResult,
	hasDarkBackground bool,
	width int,
) string {
	if result.BeforeTokens > 0 && result.AfterTokens > 0 {
		return compactionStatsBlock(agent.CompactionStats{
			BeforeTokens: result.BeforeTokens,
			AfterTokens:  result.AfterTokens,
		}, hasDarkBackground)
	}
	message := fmt.Sprintf(
		"◊ Compacted: %d → %d messages",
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

func compactionStatsBlock(stats agent.CompactionStats, hasDarkBackground bool) string {
	message := fmt.Sprintf(
		"◊ Compacted: %s → %s estimated tokens",
		formatTokenCount(stats.BeforeTokens),
		formatTokenCount(stats.AfterTokens),
	)
	color := "#6b7280"
	if hasDarkBackground {
		color = "#9399b2"
	}
	return lipgloss.NewStyle().
		Foreground(lipgloss.Color(color)).
		Render(message)
}

func modeBlock(mode agent.RunMode, permissionMode permission.Mode, width int) string {
	return statusStyle.Width(max(width-2, 18)).Render(
		"● Mode: " + modeLabel(mode) + " · Permission: " +
			strings.ToUpper(string(permissionMode)),
	)
}

func modeLabel(mode agent.RunMode) string {
	if mode == agent.ModePlanOnly {
		return "PLAN"
	}
	return "ACT"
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

func (m Model) renderAssistant(
	reply string,
	elapsed time.Duration,
	usage llm.Usage,
) string {
	rendered := renderMarkdown(m.renderer, reply)
	return assistantTextBlock(rendered, m.width) + "\n" +
		statusStyle.Render(responseSummary(elapsed, usage))
}

func (m Model) renderThinking(text string) string {
	return "● " + renderMarkdown(m.thinkingRenderer, text)
}

func renderMarkdown(renderer *glamour.TermRenderer, text string) string {
	if renderer != nil {
		if value, err := renderer.Render(text); err == nil {
			return strings.TrimSpace(value)
		}
	}
	return text
}

func responseSummary(elapsed time.Duration, usage llm.Usage) string {
	summary := "Responded in " + formatDuration(elapsed)
	if usage.Empty() {
		return summary + " · Tokens unavailable"
	}
	total := usage.InputTokens + usage.OutputTokens
	summary += fmt.Sprintf(
		" · Tokens: %s input · %s output · %s total",
		formatTokenCount(usage.InputTokens),
		formatTokenCount(usage.OutputTokens),
		formatTokenCount(total),
	)
	if usage.CacheReadInputTokens > 0 || usage.CacheCreationInputTokens > 0 {
		summary += fmt.Sprintf(
			" · Cache: %s read · %s write",
			formatTokenCount(usage.CacheReadInputTokens),
			formatTokenCount(usage.CacheCreationInputTokens),
		)
	}
	return summary
}

func formatTokenCount(tokens int64) string {
	value := strconv.FormatInt(tokens, 10)
	start := 0
	if strings.HasPrefix(value, "-") {
		start = 1
	}
	for index := len(value) - 3; index > start; index -= 3 {
		value = value[:index] + "," + value[index:]
	}
	return value
}

func formatDuration(duration time.Duration) string {
	if duration < time.Second {
		return fmt.Sprintf("%.1fs", duration.Seconds())
	}
	return fmt.Sprintf("%.0fs", duration.Seconds())
}
